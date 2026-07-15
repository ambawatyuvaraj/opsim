// Component tests (TESTING.md §1 "Frontend"): the catalog renders real api
// data; failures render as unavailable — the UI never invents state.
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi, afterEach, beforeEach } from 'vitest'
import App from './App.tsx'

beforeEach(() => sessionStorage.clear())
afterEach(() => vi.restoreAllMocks())

function mockFetch(routes: Record<string, unknown>) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: RequestInfo | URL) => {
      const url = String(input)
      for (const [path, body] of Object.entries(routes)) {
        if (url.includes(path)) {
          return Promise.resolve({ ok: true, json: () => Promise.resolve(body) } as Response)
        }
      }
      return Promise.reject(new Error('ECONNREFUSED ' + url))
    }),
  )
}

describe('catalog', () => {
  it('shows project categories first, tickets after picking one', async () => {
    mockFetch({
      '/api/scenarios': [
        {
          id: '001-checkout-crashloop',
          title: 'Checkout is down',
          level: 'intern',
          roles: ['sre'],
          summary: 'Checkout pods are crash-looping.',
          estimated_minutes: 25,
          tags: ['kubernetes'],
          project_key: 'OPS',
          project_name: 'Operations & Support',
          issue_type: 'Bug',
          issue_key: 'OPS-4821',
          labels: ['production-issue'],
          priority: 'P1',
        },
      ],
      '/api/health': { status: 'ok', checks: {} },
    })
    render(<App />)
    // Level 1: the project board — no tickets yet.
    const card = await screen.findByText('Operations & Support')
    expect(screen.queryByText('Checkout is down')).not.toBeInTheDocument()
    // Level 2: click into the project → the ticket appears.
    const { fireEvent } = await import('@testing-library/react')
    fireEvent.click(card)
    expect(await screen.findByText('Checkout is down')).toBeInTheDocument()
    expect(screen.getByText('OPS-4821')).toBeInTheDocument()
    expect(screen.getByText('start shift')).toBeInTheDocument()
    expect(await screen.findByText('api: ok')).toBeInTheDocument()
  })

  it('shows the api as unreachable when it is down — never healthy', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('ECONNREFUSED')))
    render(<App />)
    expect(await screen.findByText('api: unreachable')).toBeInTheDocument()
    expect(await screen.findByText(/catalog unavailable/)).toBeInTheDocument()
  })
})

describe('workspace', () => {
  it('shows provisioning progress before the terminal is live', async () => {
    sessionStorage.setItem('opsim.session', 'sess-1')
    mockFetch({
      '/api/sessions/sess-1/tickets': [],
      '/api/sessions/sess-1': {
        id: 'sess-1',
        scenario_id: '001-checkout-crashloop',
        state: 'provisioning',
        step: 'creating kind cluster',
        created_at: new Date().toISOString(),
      },
      '/api/health': { status: 'ok', checks: {} },
    })
    // jsdom has no WebSocket by default in this config; stub a minimal one.
    vi.stubGlobal(
      'WebSocket',
      class {
        static OPEN = 1
        readyState = 0
        onopen: (() => void) | null = null
        close() {}
        send() {}
      },
    )
    render(<App />)
    expect(await screen.findByText(/nothing is mocked/)).toBeInTheDocument()
    expect((await screen.findAllByText(/creating kind cluster/)).length).toBeGreaterThan(0)
  })
})
