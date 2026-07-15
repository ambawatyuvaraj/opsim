// Post-shift Review (#8): the feedback loop. Shows the command transcript, the
// incident timeline, the score, the author's expert notes — and a postmortem
// the user WRITES (a core SRE skill practiced, not just read).
import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, type Postmortem } from '../api.ts'
import { EvalPanel } from './panels.tsx'

function fmtSim(ns: number): string {
  const m = Math.floor(ns / 60_000_000_000)
  return `T+${Math.floor(m / 60)}h${String(m % 60).padStart(2, '0')}m`
}

export function ReviewPanel({ sessionId }: { sessionId: string }) {
  const { data, refetch } = useQuery({
    queryKey: ['review', sessionId],
    queryFn: () => api.review(sessionId),
    refetchInterval: 20000,
  })
  const [pm, setPm] = useState<Postmortem>({ summary: '', root_cause: '', remediation: '', prevention: '' })
  const [status, setStatus] = useState('')
  const [showExpert, setShowExpert] = useState(false)

  useEffect(() => {
    if (data?.postmortem) setPm(data.postmortem)
  }, [data?.postmortem])

  const save = async () => {
    setStatus('saving…')
    try {
      await api.savePostmortem(sessionId, pm)
      setStatus('saved')
      void refetch()
    } catch {
      setStatus('save failed')
    }
  }

  if (!data) return <p className="muted tabpane-pad">loading review…</p>

  const cmds = data.transcript.length
  return (
    <div className="tabpane-pad review">
      <div className="board-rule">outcome</div>
      {data.rollup ? (
        <EvalPanel vector={data.vector} rollup={data.rollup} />
      ) : (
        <p className="muted">not scored yet</p>
      )}

      <div className="board-rule" style={{ marginTop: 18 }}>
        your postmortem — write it (this is the skill)
      </div>
      <div className="pm-form">
        {(
          [
            ['summary', 'What happened — one paragraph a stakeholder could read'],
            ['root_cause', 'Root cause — the actual why, not the symptom'],
            ['remediation', 'What you did to resolve it'],
            ['prevention', 'How this is prevented from recurring'],
          ] as const
        ).map(([k, label]) => (
          <label key={k} className="pm-field">
            <span className="pm-label">{label}</span>
            <textarea
              className="field"
              rows={k === 'summary' ? 3 : 2}
              value={pm[k]}
              onChange={(e) => setPm({ ...pm, [k]: e.target.value })}
            />
          </label>
        ))}
        <div style={{ display: 'flex', gap: 10, alignItems: 'center' }}>
          <button className="btn btn-primary" onClick={() => void save()}>
            save postmortem
          </button>
          <span className="faint">{status}</span>
        </div>
      </div>

      <div className="board-rule" style={{ marginTop: 18 }}>
        command transcript · {cmds} commands · par ~{data.par_minutes} min
      </div>
      {cmds === 0 ? (
        <p className="muted">no commands captured yet — work the incident in the terminal</p>
      ) : (
        <div className="transcript">
          {data.transcript.map((t, i) => (
            <div key={i} className="tr-line">
              <span className="tr-time">{fmtSim(t.sim_time)}</span>
              <code>{t.line}</code>
            </div>
          ))}
        </div>
      )}

      {data.expert && (
        <>
          <div className="board-rule" style={{ marginTop: 18 }}>
            <button className="btn btn-mini" onClick={() => setShowExpert(!showExpert)}>
              {showExpert ? 'hide' : 'reveal'} — what an expert did
            </button>
          </div>
          {showExpert && <pre className="expert-notes">{data.expert}</pre>}
        </>
      )}
    </div>
  )
}
