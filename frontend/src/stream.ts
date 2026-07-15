// useSessionStream: ONE multiplexed WebSocket per session (BACKEND_SPEC §3,
// FRONTEND_SPEC §2), fanning typed frames out to subscribers. Terminal frames
// are highest priority: they are handled by direct callback, never queued
// through React state.
import { useCallback, useEffect, useRef, useState } from 'react'

export interface WorldEvent {
  kind: string
  detail: string
}

type Frame = { type: string } & Record<string, unknown>

export interface ClockState {
  sim_time: number
  display_time: string
  rate: number
  state: string
}

export interface SessionStream {
  connected: boolean
  events: WorldEvent[]
  vector: Record<string, number> | null
  rollup: number | null
  clock: ClockState | null
  send: (frame: Frame) => void
  /** Terminal byte sink registration (raw base64 payloads). */
  onTerminalData: (cb: (b64: string) => void) => void
}

export function useSessionStream(sessionId: string | null): SessionStream {
  const [connected, setConnected] = useState(false)
  const [events, setEvents] = useState<WorldEvent[]>([])
  const [vector, setVector] = useState<Record<string, number> | null>(null)
  const [rollup, setRollup] = useState<number | null>(null)
  const [clock, setClock] = useState<ClockState | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const termCb = useRef<((b64: string) => void) | null>(null)
  // Frames sent before the socket opens are queued, never dropped — the
  // terminal.attach race was exactly this (workspace mounts with an active
  // session while the WS is still CONNECTING).
  const pending = useRef<Frame[]>([])

  useEffect(() => {
    if (!sessionId) return
    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/sessions/${sessionId}/stream`)
    wsRef.current = ws
    ws.onopen = () => {
      setConnected(true)
      for (const f of pending.current.splice(0)) ws.send(JSON.stringify(f))
    }
    ws.onclose = () => setConnected(false)
    ws.onmessage = (ev) => {
      let frame: Frame
      try {
        frame = JSON.parse(ev.data as string) as Frame
      } catch {
        return
      }
      switch (frame.type) {
        case 'terminal.data':
          termCb.current?.(frame.data as string)
          break
        case 'eval.update':
          setVector((frame.vector as Record<string, number>) ?? null)
          setRollup(typeof frame.rollup === 'number' ? frame.rollup : null)
          break
        case 'clock.tick':
          setClock({
            sim_time: frame.sim_time as number,
            display_time: frame.display_time as string,
            rate: frame.rate as number,
            state: frame.state as string,
          })
          break
        case 'world.event': {
          const e = frame.event as WorldEvent | undefined
          if (e) setEvents((prev) => [...prev.slice(-99), e])
          break
        }
      }
    }
    return () => {
      wsRef.current = null
      ws.close()
    }
  }, [sessionId])

  // send/onTerminalData touch only refs, so they are IDENTITY-STABLE across
  // renders. This matters: the Terminal effect depends on them — if they were
  // fresh closures each render, every clock.tick frame would remount the
  // terminal (the "prompt flashes then disappears" bug).
  const send = useCallback((frame: Frame) => {
    const ws = wsRef.current
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(frame))
    else pending.current.push(frame)
  }, [])

  const onTerminalData = useCallback((cb: (b64: string) => void) => {
    termCb.current = cb
  }, [])

  return {
    connected,
    events,
    vector,
    rollup,
    clock,
    send,
    onTerminalData,
  }
}
