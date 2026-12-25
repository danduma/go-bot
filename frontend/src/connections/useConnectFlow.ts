import { useCallback, useEffect, useRef, useState } from 'react'
import { useCards } from '../chat/cards/useCards'
import type { ConnectFlow, SetupStep } from './connectChat'

export function useConnectFlow(callId: string) {
  const { calls, active } = useCards()
  const api = calls.connectChat(callId)
  const [flow, setFlow] = useState<ConnectFlow>(), [failed, setFailed] = useState(false), [busy, setBusy] = useState(false)
  const [actionFailed, setActionFailed] = useState(false)
  const locked = useRef(false), alive = useRef(false), revision = useRef(0)
  const request = useRef<AbortController>(undefined)
  const read = api.read, start = api.start, check = api.check
  const load = useCallback(async () => {
    request.current?.abort()
    const controller = request.current = new AbortController(), seen = ++revision.current
    try {
      const next = await read(controller.signal)
      if (!controller.signal.aborted && alive.current && seen === revision.current) { setFlow(next); setFailed(false) }
    } catch { if (!controller.signal.aborted && alive.current && seen === revision.current) setFailed(true) }
  }, [read])
  useEffect(() => {
    alive.current = true
    return () => { alive.current = false; ++revision.current; request.current?.abort() }
  }, [calls, callId])
  useEffect(() => {
    if (!active) return
    void load()
    return calls.onConnectionChange(() => { void load() })
  }, [active, calls, load])
  async function change(work: () => Promise<ConnectFlow>) {
    if (locked.current) return false
    locked.current = true; setBusy(true); setActionFailed(false)
    request.current?.abort()
    const seen = ++revision.current
    try {
      const next = await work()
      if (alive.current && seen === revision.current) setFlow(next)
      return true
    } catch { if (alive.current && seen === revision.current) setActionFailed(true); return false }
    finally { locked.current = false; if (alive.current) { setBusy(false); void load() } }
  }
  return { flow, failed: failed || actionFailed, busy, load, start: () => change(start), check: (step: SetupStep, values: Record<string, string>) => change(() => check(step, values)) }
}
