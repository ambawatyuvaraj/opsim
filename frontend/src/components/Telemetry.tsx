// Telemetry panel (FRONTEND_SPEC §5): raw PromQL/LogQL explorers over the REAL
// in-cluster Prometheus and Loki, via the api passthrough. No synthetic data.
import { useState } from 'react'
import { api } from '../api.ts'

type PromResult = {
  data?: { result?: Array<{ metric: Record<string, string>; value?: [number, string] }> }
}
type LokiResult = {
  data?: { result?: Array<{ stream: Record<string, string>; values?: [string, string][] }> }
}

export function TelemetryPanel({ sessionId }: { sessionId: string }) {
  const [mode, setMode] = useState<'promql' | 'logql'>('promql')
  const [query, setQuery] = useState('sum by (pod) (container_memory_working_set_bytes{namespace="default"})')
  const [out, setOut] = useState<React.ReactNode>(
    <p className="muted">Query the real Prometheus / Loki running inside the scenario cluster.</p>,
  )

  const run = async () => {
    setOut(<p className="muted">querying…</p>)
    try {
      if (mode === 'promql') {
        const res = (await api.metrics(sessionId, query)) as PromResult
        const rows = res.data?.result ?? []
        setOut(
          rows.length === 0 ? (
            <p className="muted">no series (backend answered; nothing matched)</p>
          ) : (
            rows.map((r, i) => (
              <div key={i} className="tele-metric">
                {JSON.stringify(r.metric)} → <span className="tele-val">{r.value?.[1]}</span>
              </div>
            ))
          ),
        )
      } else {
        const res = (await api.logs(sessionId, query)) as LokiResult
        const streams = res.data?.result ?? []
        const lines = streams.flatMap((s) =>
          (s.values ?? []).map(([ts, line]) => ({ ts, line, labels: s.stream })),
        )
        lines.sort((a, b) => a.ts.localeCompare(b.ts))
        setOut(
          lines.length === 0 ? (
            <p className="muted">no log lines matched</p>
          ) : (
            lines.slice(-200).map((l, i) => (
              <div key={i} className="log-line">
                <span className="l-ts">{new Date(Number(l.ts) / 1e6).toLocaleTimeString()}</span>
                {l.line}
              </div>
            ))
          ),
        )
      }
    } catch (e) {
      setOut(<p className="muted">{e instanceof Error ? e.message : 'query failed'}</p>)
    }
  }

  const preset = (m: 'promql' | 'logql') => {
    setMode(m)
    setQuery(
      m === 'promql'
        ? 'sum by (pod) (container_memory_working_set_bytes{namespace="default"})'
        : '{namespace="default"}',
    )
  }

  return (
    <div className="telemetry">
      <div className="query-bar">
        <button className={`btn btn-mini ${mode === 'promql' ? 'btn-primary' : ''}`} onClick={() => preset('promql')}>
          PromQL
        </button>
        <button className={`btn btn-mini ${mode === 'logql' ? 'btn-primary' : ''}`} onClick={() => preset('logql')}>
          LogQL
        </button>
        <input
          className="field"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && void run()}
          spellCheck={false}
        />
        <button className="btn btn-mini" onClick={() => void run()}>
          run
        </button>
      </div>
      <div className="tele-out">{out}</div>
    </div>
  )
}
