// Phase 1 workspace panels (FRONTEND_SPEC §3): tickets, infra diagram, live
// eval vector, hints, event feed. All render REAL state from the api; missing
// data is "unknown", never green (FRONTEND_SPEC §7).
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, type Ticket } from '../api.ts'
import type { WorldEvent } from '../stream.ts'

function fmtSim(ns: number | null): string {
  if (ns === null) return '—'
  const totalMin = Math.floor(ns / 60_000_000_000)
  const h = Math.floor(totalMin / 60)
  const m = totalMin % 60
  return `T+${h}h${String(m).padStart(2, '0')}m`
}

export function IncidentPanel({ sessionId, active }: { sessionId: string; active: boolean }) {
  const { data: incidents } = useQuery({
    queryKey: ['incidents', sessionId],
    queryFn: () => api.incidents(sessionId),
    refetchInterval: 10000,
    enabled: active,
  })
  const { data: events } = useQuery({
    queryKey: ['events', sessionId],
    queryFn: () => api.events(sessionId),
    refetchInterval: 15000,
    enabled: active,
  })
  if (!active) return <p className="muted">no incidents until the world is live</p>
  if (!incidents || incidents.length === 0) return <p className="muted">nothing declared (yet)</p>
  return (
    <div>
      {incidents.map((inc) => (
        <div key={inc.id} style={{ marginBottom: 12 }}>
          <div className="inc-head">
            <span className={`inc-state st-${inc.state}`}>{inc.state}</span>
            <span>{inc.key}</span>
            <span className="faint">{inc.severity}</span>
            {inc.recurrences > 0 && (
              <span className="faint">recurred ×{inc.recurrences}</span>
            )}
          </div>
          <ul className="timeline">
            {(events ?? [])
              .filter((e) => e.target === inc.key || e.controller !== 'incidents')
              .slice(-8)
              .map((e) => (
                <li key={e.id}>
                  <span className="t-time">{fmtSim(e.sim_time)}</span>{' '}
                  <span className="t-kind">{e.kind}</span>{' '}
                  <span className="faint">{e.target}</span>
                </li>
              ))}
          </ul>
        </div>
      ))}
    </div>
  )
}

export function TicketsPanel({ sessionId }: { sessionId: string }) {
  const { data, isError } = useQuery({
    queryKey: ['tickets', sessionId],
    queryFn: () => api.tickets(sessionId),
    refetchInterval: 30000,
  })
  const [open, setOpen] = useState<Ticket | null>(null)
  if (isError) return <p className="muted">tickets unavailable</p>
  return (
    <div>
      {(data ?? []).map((t) => (
        <button key={t.ID} className="ticket" onClick={() => setOpen(open?.ID === t.ID ? null : t)}>
          <span className={`prio prio-${t.Priority}`}>{t.Priority}</span>
          <span className="ticket-key">{t.Key}</span>
          <span className="ticket-title">{t.Title}</span>
          {open?.ID === t.ID && <pre className="ticket-body">{t.Body}</pre>}
        </button>
      ))}
      {data && data.length === 0 && <p className="muted">no tickets yet</p>}
    </div>
  )
}

export function InfraPanel({ sessionId, active }: { sessionId: string; active: boolean }) {
  const { data, isError } = useQuery({
    queryKey: ['infra', sessionId],
    queryFn: () => api.infra(sessionId),
    refetchInterval: 10000,
    enabled: active,
  })
  if (!active) return <p className="muted">waiting for infrastructure…</p>
  if (isError || !data) return <p className="muted">topology unavailable</p>
  return (
    <div>
      {data.nodes.map((n) => (
        <div key={n.id} className="infra-node">
          <span className={`led led-${n.health}`} title={n.health} />
          <span className="infra-kind">{n.kind}</span>
          <span>{n.label}</span>
          {n.meta?.replicas && <span className="muted"> {n.meta.replicas}</span>}
        </div>
      ))}
      {data.edges.map((e, i) => (
        <div key={i} className="infra-edge muted">
          {e.from.split('/')[1]} → {e.to.split('/')[1]}
        </div>
      ))}
    </div>
  )
}

const DIMENSION_ORDER = [
  'availability',
  'mttr',
  'infra_correctness',
  'automation_quality',
  'error_budget_burn',
  'reliability_over_time',
  'security_posture',
  'deployment_success',
  'cost_estimate',
  'maintainability',
]

export function EvalPanel({
  vector,
  rollup,
}: {
  vector: Record<string, number> | null
  rollup: number | null
}) {
  if (!vector) return <p className="muted">first evaluation pending…</p>
  const dims = DIMENSION_ORDER.filter((d) => d in vector)
  return (
    <div className="eval">
      {dims.map((d) => (
        <div key={d} className="eval-row">
          <span className="eval-dim">{d.replaceAll('_', ' ')}</span>
          <span className="eval-bar">
            <span
              className={`eval-fill ${vector[d]! >= 0.7 ? 'good' : vector[d]! >= 0.3 ? 'mid' : 'bad'}`}
              style={{ width: `${Math.round(vector[d]! * 100)}%` }}
            />
          </span>
          <span className="eval-val">{vector[d]!.toFixed(2)}</span>
        </div>
      ))}
      {rollup !== null && (
        <div className="eval-rollup">
          roll-up <strong>{rollup.toFixed(2)}</strong> {rollup >= 0.7 ? '· passing' : '· not passing yet'}
        </div>
      )}
    </div>
  )
}

export function HintsPanel({ sessionId, active }: { sessionId: string; active: boolean }) {
  const [hints, setHints] = useState<string[]>([])
  const [exhausted, setExhausted] = useState(false)
  const next = async () => {
    const res = await api.hint(sessionId, hints.length)
    if (res.available) setHints((h) => [...h, res.hint])
    else setExhausted(true)
  }
  return (
    <div>
      {hints.map((h, i) => (
        <p key={i} className="hint">
          <span className="muted">{i + 1}.</span> {h}
        </p>
      ))}
      {exhausted ? (
        <p className="muted">no more hints — you have everything you need</p>
      ) : (
        <button className="btn" disabled={!active} onClick={() => void next()}>
          {hints.length === 0 ? 'get a hint' : 'another hint'}
        </button>
      )}
    </div>
  )
}

export function EventFeed({ events }: { events: WorldEvent[] }) {
  if (events.length === 0) return <p className="muted">quiet so far</p>
  return (
    <div className="feed">
      {[...events].reverse().map((e, i) => (
        <div key={i} className="feed-row">
          <span className="feed-kind">{e.kind}</span> {e.detail}
        </div>
      ))}
    </div>
  )
}

export function CommsPanel({ sessionId, active }: { sessionId: string; active: boolean }) {
  const { data } = useQuery({
    queryKey: ['comms', sessionId],
    queryFn: () => api.comms(sessionId),
    refetchInterval: 12000,
    enabled: active,
  })
  if (!data || data.length === 0)
    return <p className="muted">#ops is quiet. Messages from the team land here at sim-times.</p>
  return (
    <div>
      {data.map((c) => (
        <div key={c.id} className="comm">
          <span className="comm-meta">
            {fmtSim(c.sim_time)} · <strong>{c.sender}</strong> · #{c.channel}
          </span>
          <p className="comm-body">{c.body}</p>
        </div>
      ))}
    </div>
  )
}

export function PostmortemPanel({ sessionId }: { sessionId: string }) {
  const { data: incidents } = useQuery({
    queryKey: ['incidents', sessionId],
    queryFn: () => api.incidents(sessionId),
    refetchInterval: 20000,
  })
  const { data: events } = useQuery({
    queryKey: ['events', sessionId],
    queryFn: () => api.events(sessionId),
    refetchInterval: 20000,
  })
  const { data: score } = useQuery({
    queryKey: ['score', sessionId],
    queryFn: () => api.score(sessionId),
    refetchInterval: 20000,
  })
  return (
    <div className="tabpane-pad" style={{ overflowY: 'auto' }}>
      <div className="board-rule">incident record</div>
      {(incidents ?? []).map((inc) => (
        <div key={inc.id} className="pm-row">
          <span className={`inc-state st-${inc.state}`}>{inc.state}</span>
          <span style={{ marginLeft: 8 }}>{inc.key}</span>
          <span className="faint" style={{ marginLeft: 8 }}>
            triggered {fmtSim(inc.triggered_at_sim)} · mitigated {fmtSim(inc.mitigated_at_sim)} ·
            resolved {fmtSim(inc.resolved_at_sim)} · recurred ×{inc.recurrences}
          </span>
        </div>
      ))}
      <div className="board-rule" style={{ marginTop: 18 }}>what actually happened (every real mutation)</div>
      <ul className="timeline">
        {(events ?? []).map((e) => (
          <li key={e.id}>
            <span className="t-time">{fmtSim(e.sim_time)}</span>{' '}
            <span className="t-kind">{e.kind}</span> <span className="faint">{e.controller} → {e.target}</span>
          </li>
        ))}
      </ul>
      <div className="board-rule" style={{ marginTop: 18 }}>outcome</div>
      {score?.evaluated ? (
        <EvalPanel vector={score.vector} rollup={score.rollup} />
      ) : (
        <p className="muted">not evaluated yet</p>
      )}
    </div>
  )
}
