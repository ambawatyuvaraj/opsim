// The board (BACKEND_SPEC §2 /api/scenarios): Jira-style PROJECTS first —
// the user picks a practice area, then sees that project's stories/tasks/bugs
// with full ticket detail before starting a shift.
import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, type ScenarioSummary } from '../api.ts'

const PROJECT_BLURB: Record<string, string> = {
  INFRA: 'Write and apply real Terraform against a real cloud sandbox — state backends, modules, provisioning discipline.',
  REL: 'Broken rollouts, registries, pipelines — ship it and keep it shipped.',
  OPS: 'Live incidents: crash loops, OOM kills, multi-fault triage under a ticking error budget.',
  SEC: 'Certificates, credential rotation, token cascades — fix it without widening the blast radius.',
  NET: 'Services that route nowhere, upstreams that resolve nothing, 502s at the edge.',
  CAP: 'Quotas, scheduling, right-sizing — make it fit and make it scale.',
  DATA: 'Storage classes, volume claims, stateful workloads that must not lose data.',
}

const ISSUE_ORDER = ['Story', 'Task', 'Bug', 'Incident']

function IssueChip({ type }: { type: string }) {
  return <span className={`issue-chip issue-${type.toLowerCase()}`}>{type}</span>
}

function ProjectBoard({
  scenarios,
  onPick,
}: {
  scenarios: ScenarioSummary[]
  onPick: (key: string) => void
}) {
  const projects = useMemo(() => {
    const by = new Map<string, { name: string; items: ScenarioSummary[] }>()
    for (const s of scenarios) {
      const k = s.project_key || 'OPS'
      if (!by.has(k)) by.set(k, { name: s.project_name || k, items: [] })
      by.get(k)!.items.push(s)
    }
    return [...by.entries()].sort((a, b) => a[0].localeCompare(b[0]))
  }, [scenarios])

  return (
    <>
      <div className="board-rule">projects — pick a practice area</div>
      <div className="project-grid">
        {projects.map(([key, p]) => {
          const counts = new Map<string, number>()
          for (const it of p.items) counts.set(it.issue_type, (counts.get(it.issue_type) ?? 0) + 1)
          return (
            <button key={key} className="project-card" onClick={() => onPick(key)}>
              <span className="project-key">{key}</span>
              <h3 className="project-name">{p.name}</h3>
              <p className="project-blurb">{PROJECT_BLURB[key] ?? ''}</p>
              <div className="project-counts">
                {ISSUE_ORDER.filter((t) => counts.has(t)).map((t) => (
                  <span key={t}>
                    <IssueChip type={t} /> ×{counts.get(t)}
                  </span>
                ))}
              </div>
            </button>
          )
        })}
      </div>
    </>
  )
}

function TicketCard({
  s,
  onStart,
}: {
  s: ScenarioSummary
  onStart: (id: string) => void
}) {
  const [open, setOpen] = useState(false)
  const { data: detail } = useQuery({
    queryKey: ['scenario', s.id],
    queryFn: () => api.scenario(s.id),
    enabled: open,
  })
  return (
    <div className="scenario-card ticket-card">
      <div className="ticket-card-head">
        <IssueChip type={s.issue_type} />
        <span className="issue-key">{s.issue_key}</span>
        <span className={`level level-${s.level}`}>{s.level}</span>
        <span className={`prio prio-${s.priority}`}>{s.priority}</span>
        <span className="scenario-meta">~{s.estimated_minutes} min</span>
        <span style={{ flex: 1 }} />
        <button className="btn btn-mini" onClick={() => setOpen(!open)}>
          {open ? 'collapse' : 'details'}
        </button>
        <button className="btn btn-mini btn-primary" onClick={() => onStart(s.id)}>
          start shift
        </button>
      </div>
      <h3 className="scenario-title">{s.title}</h3>
      <p className="scenario-sum">{s.summary}</p>
      <div className="ticket-labels">
        {s.labels.map((l) => (
          <span key={l} className="label-chip">{l}</span>
        ))}
      </div>
      {open && (
        <div className="ticket-detail">
          {detail ? (
            <>
              <div className="board-rule">{detail.ticket.key} · {detail.ticket.issue_type} · reported by {detail.ticket.reported_by}</div>
              <pre className="ticket-body">{detail.ticket.body}</pre>
            </>
          ) : (
            <p className="muted">loading ticket…</p>
          )}
        </div>
      )}
    </div>
  )
}

export function Catalog({ onStart }: { onStart: (scenarioId: string) => void }) {
  const { data, isLoading, isError } = useQuery({ queryKey: ['scenarios'], queryFn: api.scenarios })
  const [project, setProject] = useState<string | null>(
    () => new URLSearchParams(location.search).get('project'),
  )

  const scenarios = data ?? []
  // Curriculum ordering (#8): within a project, present easiest-first so a
  // learner has a sensible progression instead of an arbitrary key order.
  const LEVEL_ORDER = ['intern', 'junior', 'mid', 'senior', 'staff']
  const inProject = scenarios
    .filter((s) => (s.project_key || 'OPS') === project)
    .sort(
      (a, b) =>
        LEVEL_ORDER.indexOf(a.level) - LEVEL_ORDER.indexOf(b.level) ||
        ISSUE_ORDER.indexOf(a.issue_type) - ISSUE_ORDER.indexOf(b.issue_type) ||
        a.issue_key.localeCompare(b.issue_key),
    )
  const projectName = inProject[0]?.project_name ?? project

  return (
    <div className="catalog">
      <p className="catalog-kicker">Acme Retail · Site Reliability · Shift Board</p>
      <h1>
        You&apos;re <em>on call.</em>
      </h1>
      <p className="catalog-sub">
        Pick a practice area, then a ticket. You inherit real infrastructure and its problems: a
        ticket describes a symptom, never a cause. Real cluster, real terminal, real cloud
        sandbox, real consequences — scored on outcomes, not on which commands you type.
      </p>

      {isLoading && <p className="muted">loading the board…</p>}
      {isError && <p className="muted">catalog unavailable — is the api up?</p>}

      {!project ? (
        <ProjectBoard scenarios={scenarios} onPick={setProject} />
      ) : (
        <>
          <div className="board-rule">
            <button className="btn btn-mini" onClick={() => setProject(null)}>
              ◂ all projects
            </button>
            <span style={{ marginLeft: 10 }}>
              {project} — {projectName}
            </span>
          </div>
          {inProject.map((s) => (
            <TicketCard key={s.id} s={s} onStart={onStart} />
          ))}
        </>
      )}
    </div>
  )
}
