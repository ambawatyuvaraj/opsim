// Thin client for the platform api (BACKEND_SPEC §2). The UI reads real state
// through the api and never invents it (FRONTEND_SPEC §7): a failed fetch is
// surfaced as "unreachable"/unknown, never rendered as healthy.

export type HealthStatus = 'ok' | 'degraded' | 'unreachable'

export interface Health {
  status: HealthStatus
  checks: Record<string, string>
}

export async function fetchHealth(): Promise<Health> {
  try {
    const res = await fetch('/api/health')
    const body = (await res.json()) as Health
    return { status: body.status, checks: body.checks ?? {} }
  } catch {
    return { status: 'unreachable', checks: {} }
  }
}

async function getJSON<T>(url: string): Promise<T> {
  const res = await fetch(url)
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as { title?: string; detail?: string }
    throw new Error(body.detail || body.title || `${res.status} ${url}`)
  }
  return res.json() as Promise<T>
}

export interface ScenarioSummary {
  id: string
  title: string
  level: string
  roles: string[]
  summary: string
  estimated_minutes: number
  tags: string[]
  project_key: string
  project_name: string
  issue_type: string
  issue_key: string
  labels: string[]
  priority: string
}

export interface ScenarioDetail {
  id: string
  title: string
  project: { key: string; name: string }
  ticket: {
    key: string
    priority: string
    issue_type: string
    title: string
    labels: string[]
    body: string
    reported_by: string
  }
  hints_available: number
}

export interface Ticket {
  ID: string
  Key: string
  Title: string
  Body: string
  Priority: string
  Status: string
}

export interface SessionInfo {
  id: string
  scenario_id: string
  state: string // provisioning|active|paused|ended|failed
  step?: string
  cluster?: string
  repo?: string // first seeded repo (Files tab)
  created_at: string
}

export interface InfraGraph {
  nodes: Array<{
    id: string
    label: string
    kind: string
    health: 'healthy' | 'degraded' | 'down' | 'unknown'
    meta?: Record<string, string>
  }>
  edges: Array<{ from: string; to: string; label?: string }>
}

export interface ScoreState {
  vector: Record<string, number>
  rollup: number
  evaluated?: boolean
}

export interface HintResponse {
  hint: string
  available: boolean
  shown: number
}

export interface RepoEntry {
  path: string
  type: 'file' | 'dir'
  size: number
}

export interface Incident {
  id: string
  key: string
  state: string
  severity: string
  root_cause_addressed: boolean
  triggered_at_sim: number | null
  mitigated_at_sim: number | null
  resolved_at_sim: number | null
  recurrences: number
}

export interface Postmortem {
  summary: string
  root_cause: string
  remediation: string
  prevention: string
}

export interface Review {
  transcript: Array<{ sim_time: number; wall_at: string; line: string }>
  events: SimEvent[]
  incidents: Incident[]
  postmortem: Postmortem
  vector: Record<string, number>
  rollup: number
  expert: string
  par_minutes: number
}

export interface Comm {
  id: string
  sim_time: number
  sender: string
  channel: string
  body: string
}

export interface SimEvent {
  id: string
  sim_time: number
  controller: string
  kind: string
  target: string
  created_at: string
}

export const api = {
  scenarios: () => getJSON<ScenarioSummary[]>('/api/scenarios'),
  scenario: (id: string) => getJSON<ScenarioDetail>(`/api/scenarios/${id}`),
  createSession: async (scenarioId: string): Promise<{ id: string }> => {
    const res = await fetch('/api/sessions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scenario_id: scenarioId }),
    })
    if (!res.ok) {
      const body = (await res.json().catch(() => ({}))) as { detail?: string; title?: string }
      throw new Error(body.detail || body.title || 'could not start session')
    }
    return res.json() as Promise<{ id: string }>
  },
  session: (id: string) => getJSON<SessionInfo>(`/api/sessions/${id}`),
  endSession: (id: string) => fetch(`/api/sessions/${id}`, { method: 'DELETE' }),
  tickets: (id: string) => getJSON<Ticket[]>(`/api/sessions/${id}/tickets`),
  infra: (id: string) => getJSON<InfraGraph>(`/api/sessions/${id}/infra`),
  score: (id: string) => getJSON<ScoreState>(`/api/sessions/${id}/score`),
  hint: (id: string, shown: number) =>
    getJSON<HintResponse>(`/api/sessions/${id}/hints?shown=${shown}`),
  pause: (id: string) => fetch(`/api/sessions/${id}/pause`, { method: 'POST' }),
  resume: (id: string) => fetch(`/api/sessions/${id}/resume`, { method: 'POST' }),
  incidents: (id: string) => getJSON<Incident[]>(`/api/sessions/${id}/incidents`),
  comms: (id: string) => getJSON<Comm[]>(`/api/sessions/${id}/comms`),
  review: (id: string) => getJSON<Review>(`/api/sessions/${id}/review`),
  savePostmortem: async (id: string, pm: Postmortem) => {
    const res = await fetch(`/api/sessions/${id}/postmortem`, {
      method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(pm),
    })
    if (!res.ok) throw new Error('save failed')
    return res.json()
  },
  events: (id: string) => getJSON<SimEvent[]>(`/api/sessions/${id}/events`),
  repoTree: (id: string, repo: string, dir: string) =>
    getJSON<RepoEntry[]>(`/api/sessions/${id}/repos/${repo}/tree?dir=${encodeURIComponent(dir)}`),
  repoFile: (id: string, repo: string, path: string) =>
    getJSON<{ path: string; sha: string; content: string }>(
      `/api/sessions/${id}/repos/${repo}/file?path=${encodeURIComponent(path)}`,
    ),
  repoSave: async (id: string, repo: string, path: string, content: string) => {
    const res = await fetch(`/api/sessions/${id}/repos/${repo}/file`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, content }),
    })
    if (!res.ok) {
      const body = (await res.json().catch(() => ({}))) as { detail?: string }
      throw new Error(body.detail || 'commit failed')
    }
    return res.json() as Promise<{ status: string }>
  },
  metrics: (id: string, query: string) =>
    getJSON<unknown>(`/api/sessions/${id}/metrics?query=${encodeURIComponent(query)}`),
  logs: (id: string, q: string) =>
    getJSON<unknown>(`/api/sessions/${id}/logs?q=${encodeURIComponent(q)}`),
  infraStatus: () => getJSON<{ clusters: number; containers: number }>('/api/admin/infra-status'),
  teardownAll: () =>
    fetch('/api/admin/teardown-all', { method: 'POST' }).then((r) =>
      r.json() as Promise<{ clusters_removed: number; containers_removed: number }>,
    ),
}
