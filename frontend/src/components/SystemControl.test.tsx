// SystemControl (#infra-buttons): top-right popover — live counts + a
// confirm-gated teardown, plus the platform-control link.
import { render, screen, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { describe, expect, it, vi, afterEach } from 'vitest'
import { SystemControl } from './SystemControl.tsx'

afterEach(() => vi.restoreAllMocks())

function renderWithQuery(ui: React.ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const status = (c: number, k: number) => ({
  ok: true,
  json: () => Promise.resolve({ clusters: c, containers: k }),
})

async function openPopover() {
  renderWithQuery(<SystemControl />)
  fireEvent.click(await screen.findByText('System'))
}

// The platform section pings :8090 (no-cors). Default: panel reachable.
function fetchMock(routes: Record<string, unknown>, panelUp = true) {
  return vi.fn((input: RequestInfo | URL) => {
    const url = String(input)
    if (url.includes(':8090')) return panelUp ? Promise.resolve({} as Response) : Promise.reject(new Error('refused'))
    for (const [path, body] of Object.entries(routes)) {
      if (url.includes(path)) return Promise.resolve(body as Response)
    }
    return Promise.reject(new Error('unexpected ' + url))
  })
}

describe('SystemControl', () => {
  it('opens to show counts, the teardown, and the platform-control link', async () => {
    vi.stubGlobal('fetch', fetchMock({ '/api/admin/infra-status': status(2, 1) }))
    await openPopover()
    expect(await screen.findByText(/2 clusters · 1 container/)).toBeInTheDocument()
    expect(screen.getByText('Tear down all sim infrastructure')).not.toBeDisabled()
    expect(await screen.findByText('Open platform control ↗')).toBeInTheDocument()
  })

  it('shows guidance (no dead link) when the platform panel is not running', async () => {
    vi.stubGlobal('fetch', fetchMock({ '/api/admin/infra-status': status(0, 0) }, false))
    await openPopover()
    expect(await screen.findByText(/Control panel not running/)).toBeInTheDocument()
    expect(screen.queryByText('Open platform control ↗')).not.toBeInTheDocument()
  })

  it('disables teardown when nothing is running', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(status(0, 0) as Response)))
    await openPopover()
    expect(await screen.findByText(/0 clusters · 0 containers/)).toBeInTheDocument()
    expect(screen.getByText('Tear down all sim infrastructure')).toBeDisabled()
  })

  it('tears down after confirm and reports the result', async () => {
    const teardown = vi.fn(() =>
      Promise.resolve({ ok: true, json: () => Promise.resolve({ clusters_removed: 2, containers_removed: 1 }) }),
    )
    vi.stubGlobal(
      'fetch',
      vi.fn((input: RequestInfo | URL) => {
        if (String(input).includes('teardown-all')) return teardown()
        return Promise.resolve(status(2, 1) as Response)
      }),
    )
    vi.stubGlobal('confirm', vi.fn(() => true))
    await openPopover()
    await screen.findByText(/2 clusters · 1 container/)
    fireEvent.click(screen.getByText('Tear down all sim infrastructure'))
    expect(await screen.findByText(/removed 2 cluster\(s\), 1 container\(s\)/)).toBeInTheDocument()
    expect(teardown).toHaveBeenCalled()
  })

  it('does nothing when the confirm is declined', async () => {
    const teardown = vi.fn()
    vi.stubGlobal(
      'fetch',
      vi.fn((input: RequestInfo | URL) => {
        if (String(input).includes('teardown-all')) return teardown()
        return Promise.resolve(status(1, 0) as Response)
      }),
    )
    vi.stubGlobal('confirm', vi.fn(() => false))
    await openPopover()
    await screen.findByText(/1 cluster · 0 containers/)
    fireEvent.click(screen.getByText('Tear down all sim infrastructure'))
    expect(teardown).not.toHaveBeenCalled()
  })
})
