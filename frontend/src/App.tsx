// The SHIFT CONSOLE (FRONTEND_SPEC §1, Phase 4): catalog → provisioning → the
// full on-call workspace. Every panel reads REAL state through the api; the
// UI never simulates anything (FRONTEND_SPEC §7).
import { useEffect, useState } from 'react'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { api, fetchHealth, type Health } from './api.ts'
import { useSessionStream } from './stream.ts'
import { TerminalPanel } from './components/Terminal.tsx'
import { Catalog } from './components/Catalog.tsx'
import { FilesPanel } from './components/Files.tsx'
import { TelemetryPanel } from './components/Telemetry.tsx'
import { ReviewPanel } from './components/Review.tsx'
import { DashboardsPanel } from './components/Dashboards.tsx'
import { SystemControl } from './components/SystemControl.tsx'
import {
  TicketsPanel,
  InfraPanel,
  EvalPanel,
  HintsPanel,
  EventFeed,
  IncidentPanel,
  CommsPanel,
} from './components/panels.tsx'

// Queries poll on intervals, so failed fetches recover on the next cycle —
// no need for react-query's exponential retry (and tests stay deterministic).
const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } },
})

function HealthChip() {
  const [health, setHealth] = useState<Health | null>(null)
  useEffect(() => {
    let cancelled = false
    const poll = async () => {
      const h = await fetchHealth()
      if (!cancelled) setHealth(h)
    }
    void poll()
    const id = setInterval(() => void poll(), 10000)
    return () => {
      cancelled = true
      clearInterval(id)
    }
  }, [])
  const status = health?.status ?? 'unknown'
  return <span className={`chip chip-${status}`}>api: {status}</span>
}

function SimClock({
  sessionId,
  stream,
}: {
  sessionId: string
  stream: ReturnType<typeof useSessionStream>
}) {
  const c = stream.clock
  if (!c) return <span className="clock-mode">sim-clock —</span>
  const paused = c.state === 'paused'
  const pace =
    c.rate >= 3600 ? 'fast-forward ×3600' : c.rate >= 60 ? 'working pace ×60' : 'real-time · incident'
  return (
    <span className="clock" style={{ display: 'flex', alignItems: 'center' }}>
      <span className="clock-time">{c.display_time}</span>
      <span className="clock-mode">{paused ? 'holding' : pace}</span>
      <button
        className="btn btn-mini"
        onClick={() => void (paused ? api.resume(sessionId) : api.pause(sessionId))}
      >
        {paused ? 'resume' : 'hold'}
      </button>
    </span>
  )
}

function Panel({ idx, title, children }: { idx: string; title: string; children: React.ReactNode }) {
  return (
    <section className="panel">
      <header className="panel-title">
        <span className="idx">{idx}</span>
        {title}
      </header>
      <div className="panel-body">{children}</div>
    </section>
  )
}

type Tab = 'terminal' | 'files' | 'telemetry' | 'dashboards' | 'review'

function Workspace({ sessionId, onEnd }: { sessionId: string; onEnd: () => void }) {
  const stream = useSessionStream(sessionId)
  const [tab, setTab] = useState<Tab>(() => {
    const t = new URLSearchParams(location.search).get('tab')
    return t === 'files' || t === 'telemetry' || t === 'dashboards' || t === 'review' ? t : 'terminal'
  })
  const { data: session } = useQuery({
    queryKey: ['session', sessionId],
    queryFn: () => api.session(sessionId),
    refetchInterval: (q) => (q.state.data?.state === 'provisioning' ? 2000 : 15000),
  })
  const active = session?.state === 'active'
  const failed = session?.state === 'failed'
  const repo = session?.repo ?? 'checkout'

  const endShift = async () => {
    await api.endSession(sessionId)
    onEnd()
  }

  return (
    <div className="shell">
      <header className="topbar">
        <span className="top-cell brand">
          <span className="brand-inf">∞</span> OPSIM
        </span>
        <span className="top-cell faint">ACME RETAIL · SRE</span>
        <span className="top-cell">
          <SimClock sessionId={sessionId} stream={stream} />
        </span>
        <span className="top-cell">
          <span className={`chip ${active ? 'chip-ok' : 'chip-unknown'}`}>
            {session?.state ?? '…'}
          </span>
        </span>
        <span className="spacer" />
        <span className="top-cell">
          <HealthChip />
        </span>
        <span className="top-cell">
          <button className="btn btn-mini" onClick={() => void endShift()}>
            end shift
          </button>
        </span>
      </header>

      <aside className="left">
        <Panel idx="01" title="Queue">
          <TicketsPanel sessionId={sessionId} />
        </Panel>
        <Panel idx="02" title="Topology">
          <InfraPanel sessionId={sessionId} active={active} />
        </Panel>
      </aside>

      <main className="center">
        <nav className="tabs">
          <button className={`tab ${tab === 'terminal' ? 'active' : ''}`} onClick={() => setTab('terminal')}>
            Terminal
          </button>
          <button className={`tab ${tab === 'files' ? 'active' : ''}`} onClick={() => setTab('files')}>
            Files
          </button>
          <button className={`tab ${tab === 'telemetry' ? 'active' : ''}`} onClick={() => setTab('telemetry')}>
            Telemetry
          </button>
          <button className={`tab ${tab === 'dashboards' ? 'active' : ''}`} onClick={() => setTab('dashboards')}>
            Dashboards
          </button>
          <button className={`tab ${tab === 'review' ? 'active' : ''}`} onClick={() => setTab('review')}>
            Review
          </button>
        </nav>
        <div className="tabpane">
          {!active ? (
            failed ? (
              <div className="provisioning">
                <p className="muted">provisioning failed — end shift and retry (api logs have details)</p>
              </div>
            ) : (
              <div className="provisioning">
                <div className="prov-meter" />
                <span className="step">{session?.step ?? 'standing up your world'}</span>
                <p className="faint" style={{ maxWidth: 420, textAlign: 'center' }}>
                  a real Kubernetes cluster, a seeded Git repo, observability and a jump box
                  are being created on this machine — nothing is mocked
                </p>
              </div>
            )
          ) : (
            <>
              {/* The terminal stays MOUNTED across tab switches (display
                  toggled): unmounting would lose scrollback and the live
                  PTY wiring — one shell session per shift, like a real one. */}
              <div style={{ display: tab === 'terminal' ? 'flex' : 'none', flex: 1, minHeight: 0 }}>
                <TerminalPanel stream={stream} active={active} />
              </div>
              {tab === 'files' && <FilesPanel sessionId={sessionId} repo={repo} />}
              {tab === 'telemetry' && <TelemetryPanel sessionId={sessionId} />}
              {tab === 'dashboards' && <DashboardsPanel sessionId={sessionId} />}
              {tab === 'review' && <ReviewPanel sessionId={sessionId} />}
            </>
          )}
        </div>
      </main>

      <aside className="right">
        <Panel idx="03" title="Incident">
          <IncidentPanel sessionId={sessionId} active={active} />
        </Panel>
        <Panel idx="04" title="Hints">
          <HintsPanel sessionId={sessionId} active={active} />
        </Panel>
        <Panel idx="05" title="Comms">
          <CommsPanel sessionId={sessionId} active={active} />
        </Panel>
      </aside>

      <footer className="bottom">
        <Panel idx="06" title="Outcome vector — scored on results">
          <EvalPanel vector={stream.vector} rollup={stream.rollup} />
        </Panel>
        <Panel idx="07" title="Event log">
          <EventFeed events={stream.events} />
        </Panel>
      </footer>
    </div>
  )
}

function Root() {
  const [sessionId, setSessionId] = useState<string | null>(() => {
    // Deep link: ?session=<id> adopts a session (also handy for tooling).
    const fromURL = new URLSearchParams(location.search).get('session')
    if (fromURL) {
      sessionStorage.setItem('opsim.session', fromURL)
      return fromURL
    }
    return sessionStorage.getItem('opsim.session') || null
  })

  const start = async (scenarioId: string) => {
    const { id } = await api.createSession(scenarioId)
    sessionStorage.setItem('opsim.session', id)
    setSessionId(id)
  }

  const end = () => {
    sessionStorage.removeItem('opsim.session')
    setSessionId(null)
  }

  if (!sessionId) {
    return (
      <div className="catalog-wrap">
        <Catalog onStart={(id) => void start(id)} />
        <footer className="catalog-foot">
          <HealthChip />
        </footer>
      </div>
    )
  }
  return <Workspace sessionId={sessionId} onEnd={end} />
}

export default function App() {
  return (
    <QueryClientProvider client={queryClient}>
      {/* Fixed top-right: system + platform control, everywhere in the console. */}
      <div className="sysctl-anchor">
        <SystemControl />
      </div>
      <Root />
    </QueryClientProvider>
  )
}
