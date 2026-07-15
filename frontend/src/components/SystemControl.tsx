// SystemControl (#infra-buttons): a top-right popover with the two infra
// controls, each spelled out — WHAT it does, HOW, and WHAT is affected.
//
//  1. Sim infrastructure  — the api CAN tear down every scenario's cluster.
//  2. Whole platform      — start/stop/restart Postgres/Redis/Gitea/API/console.
//     This lives in the standalone opsimctl panel because a console served BY
//     the platform cannot stop the server it runs on.
import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api.ts'

const PANEL_URL = 'http://127.0.0.1:8090'

export function SystemControl() {
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')
  // Is the standalone opsimctl panel actually running? A no-cors ping resolves
  // (opaque) if it answers and rejects on connection-refused — so we never send
  // the user to a dead :8090 tab. Only polled while the popover is open.
  const [panelUp, setPanelUp] = useState<boolean | null>(null)
  useEffect(() => {
    if (!open) return
    let cancelled = false
    const check = () =>
      fetch(PANEL_URL + '/status', { mode: 'no-cors' })
        .then(() => !cancelled && setPanelUp(true))
        .catch(() => !cancelled && setPanelUp(false))
    void check()
    const id = setInterval(() => void check(), 4000)
    return () => {
      cancelled = true
      clearInterval(id)
    }
  }, [open])
  const { data } = useQuery({
    queryKey: ['infra-status'],
    queryFn: api.infraStatus,
    refetchInterval: 5000,
    retry: false,
  })
  const clusters = data?.clusters ?? 0
  const containers = data?.containers ?? 0
  const running = clusters + containers

  const teardown = async () => {
    if (
      !confirm(
        `Destroy ALL running sim infrastructure?\n\n` +
          `• ${clusters} Kubernetes cluster(s) + ${containers} container(s) will be deleted\n` +
          `• every active practice session ends\n` +
          `• the platform (this console, the API, Postgres…) keeps running\n\n` +
          `Use this to reclaim memory/CPU between sessions.`,
      )
    )
      return
    setBusy(true)
    setMsg('tearing down…')
    try {
      const r = await api.teardownAll()
      setMsg(`removed ${r.clusters_removed} cluster(s), ${r.containers_removed} container(s)`)
      void qc.invalidateQueries({ queryKey: ['infra-status'] })
    } catch (e) {
      setMsg(e instanceof Error ? e.message : 'teardown failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="sysctl">
      <button
        className={`sysctl-toggle ${open ? 'is-open' : ''}`}
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        title="System & infrastructure control"
      >
        <span className={`sysctl-dot ${running > 0 ? 'live' : ''}`} />
        System
        <span className="sysctl-caret">{open ? '▴' : '▾'}</span>
      </button>

      {open && (
        <>
          <div className="sysctl-scrim" onClick={() => setOpen(false)} />
          <div className="sysctl-pop" role="dialog" aria-label="System control">
            <div className="sysctl-pop-head">System control</div>

            <section className="sysctl-sec">
              <div className="sysctl-sec-top">
                <span className="sysctl-sec-title">Sim infrastructure</span>
                <span className="sysctl-count">
                  {clusters} cluster{clusters === 1 ? '' : 's'} · {containers} container
                  {containers === 1 ? '' : 's'}
                </span>
              </div>
              <p className="sysctl-what">
                The Kubernetes clusters and containers spun up for practice scenarios.
              </p>
              <button
                className="btn btn-danger sysctl-act"
                onClick={() => void teardown()}
                disabled={busy || running === 0}
              >
                Tear down all sim infrastructure
              </button>
              <p className="sysctl-affect">
                <strong>Affects:</strong> deletes every scenario cluster + container and{' '}
                <em>ends all active sessions</em>. The platform keeps running. Use it to reclaim
                memory/CPU.{' '}
                {running === 0 && <span className="sysctl-idle">— nothing running</span>}
              </p>
              {msg && <p className="sysctl-msg">{msg}</p>}
            </section>

            <div className="sysctl-rule" />

            <section className="sysctl-sec">
              <div className="sysctl-sec-top">
                <span className="sysctl-sec-title">Whole platform — start / stop</span>
              </div>
              <p className="sysctl-what">
                Postgres · Redis · Gitea · registry · the API · this console. The switch for the
                entire local simulator.
              </p>
              {panelUp === false ? (
                <>
                  <div className="sysctl-act sysctl-off">
                    <span className="sysctl-dot" /> Control panel not running
                  </div>
                  <p className="sysctl-affect">
                    Start it once — run <code>opsim panel</code> in a terminal (or{' '}
                    <code>opsim up</code> starts it for you). It runs <em>outside</em> the platform
                    so it survives a full stop, which is why it can offer Start / Stop / Restart when
                    the console itself can’t. This button lights up the moment it’s running.
                  </p>
                </>
              ) : (
                <>
                  <a
                    className="btn btn-primary sysctl-act"
                    href={PANEL_URL}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Open platform control ↗
                  </a>
                  <p className="sysctl-affect">
                    <strong>Why a separate page:</strong> this console is <em>served by</em> the
                    platform, so it can’t stop the server it runs on. Start / Stop / Restart
                    everything from the standalone panel at <code>{PANEL_URL}</code>.
                  </p>
                </>
              )}
            </section>
          </div>
        </>
      )}
    </div>
  )
}
