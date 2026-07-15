// Real PTY terminal (ADR-006, FRONTEND_SPEC §3): xterm.js as a dumb fast pipe
// over the session stream's terminal frames. No emulation, no interception.
import { useEffect, useRef } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import type { SessionStream } from '../stream.ts'

export function TerminalPanel({ stream, active }: { stream: SessionStream; active: boolean }) {
  const holder = useRef<HTMLDivElement>(null)
  const attached = useRef(false)
  // Depend on the STABLE pieces only — never the stream object itself, whose
  // identity changes with every frame-driven render. Depending on it remounts
  // the terminal every ~2s (clock.tick) and wipes the screen.
  const { send, onTerminalData, connected } = stream

  useEffect(() => {
    // connected in the deps: if the socket reconnects, tear down and
    // re-attach a fresh PTY instead of writing into a dead pipe.
    if (!holder.current || !active || !connected || attached.current) return
    attached.current = true

    const term = new XTerm({
      fontFamily: '"JetBrains Mono", ui-monospace, monospace',
      fontSize: 13,
      cursorBlink: true,
      theme: { background: '#14161a' },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(holder.current)
    fit.fit()

    const b64encode = (s: string) => btoa(String.fromCharCode(...new TextEncoder().encode(s)))
    const b64decode = (b64: string) => {
      const bin = atob(b64)
      const bytes = new Uint8Array(bin.length)
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
      return bytes
    }

    onTerminalData((b64) => term.write(b64decode(b64)))
    send({ type: 'terminal.attach', target: 'jump' })
    send({ type: 'terminal.resize', cols: term.cols, rows: term.rows })

    const onData = term.onData((data) => send({ type: 'terminal.data', data: b64encode(data) }))
    const onResize = term.onResize(({ cols, rows }) =>
      send({ type: 'terminal.resize', cols, rows }),
    )
    const ro = new ResizeObserver(() => fit.fit())
    ro.observe(holder.current)

    return () => {
      onData.dispose()
      onResize.dispose()
      ro.disconnect()
      term.dispose()
      attached.current = false
    }
  }, [send, onTerminalData, active, connected])

  return <div className="terminal-holder" ref={holder} />
}
