// Dashboards (#4): a LIVE mini-dashboard over the REAL in-cluster Prometheus,
// via the api passthrough (the same path the prom probes + Telemetry use).
//
// This deliberately does NOT embed the Grafana SPA in an iframe: Grafana served
// through the Kubernetes API-server service-proxy cannot resolve its own
// sub-path assets (serve_from_sub_path=true redirect-loops; =false fails to load
// application files) — a genuine limitation of that proxy path, verified in a
// browser. Rather than ship a broken iframe, we render the metrics that matter
// for an incident directly. Grafana Explore-style ad-hoc queries live in the
// Telemetry tab; the ticket names the exact PromQL/LogQL to run.
import { useQuery } from '@tanstack/react-query'
import { api } from '../api.ts'

type PromResult = {
  data?: { result?: Array<{ metric: Record<string, string>; value?: [number, string] }> }
}

interface Panel {
  title: string
  unit: string
  query: string
  scale?: (v: number) => number // raw → displayed
  warn?: number // display value above which the bar goes amber/alarm
}

const PANELS: Panel[] = [
  {
    title: 'Container memory (working set)',
    unit: 'MiB',
    query: 'sum by (pod) (container_memory_working_set_bytes{namespace="default",container!=""})',
    scale: (v) => v / 1024 / 1024,
    warn: 160,
  },
  {
    title: 'Container CPU',
    unit: 'mcores',
    query:
      'sum by (pod) (rate(container_cpu_usage_seconds_total{namespace="default",container!=""}[2m]))',
    scale: (v) => v * 1000,
    warn: 150,
  },
]

function MetricPanel({ sessionId, panel }: { sessionId: string; panel: Panel }) {
  const { data, error, isLoading } = useQuery({
    queryKey: ['dash', sessionId, panel.query],
    queryFn: () => api.metrics(sessionId, panel.query) as Promise<PromResult>,
    refetchInterval: 10000,
    retry: false,
  })

  const rows = (data?.data?.result ?? [])
    .map((r) => ({
      pod: r.metric.pod ?? JSON.stringify(r.metric),
      v: (panel.scale ?? ((x) => x))(Number(r.value?.[1] ?? 0)),
    }))
    .sort((a, b) => b.v - a.v)
  const max = Math.max(1, ...rows.map((r) => r.v))

  return (
    <div className="dash-panel">
      <div className="dash-panel-head">
        <span className="dash-title">{panel.title}</span>
        <span className="dash-unit">{panel.unit}</span>
      </div>
      {isLoading ? (
        <p className="faint">querying prometheus…</p>
      ) : error ? (
        <p className="faint">
          prometheus not ready yet — the observability stack warms up ~2–3 min after shift start
        </p>
      ) : rows.length === 0 ? (
        <p className="faint">no series</p>
      ) : (
        <div className="dash-bars">
          {rows.map((r, i) => {
            const hot = panel.warn != null && r.v >= panel.warn
            return (
              <div key={i} className="dash-row">
                <span className="dash-pod">{r.pod}</span>
                <span className="dash-track">
                  <span
                    className={`dash-fill ${hot ? 'dash-hot' : ''}`}
                    style={{ width: `${Math.max(2, (r.v / max) * 100)}%` }}
                  />
                </span>
                <span className={`dash-val ${hot ? 'dash-val-hot' : ''}`}>
                  {r.v.toFixed(r.v >= 100 ? 0 : 1)}
                </span>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

export function DashboardsPanel({ sessionId }: { sessionId: string }) {
  return (
    <div className="dashboards tabpane-pad">
      <p className="dash-kicker">
        Live from the scenario cluster&apos;s real Prometheus · refreshes every 10s · ad-hoc
        PromQL/LogQL in the Telemetry tab
      </p>
      {PANELS.map((p) => (
        <MetricPanel key={p.title} sessionId={sessionId} panel={p} />
      ))}
    </div>
  )
}
