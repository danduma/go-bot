import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import type { Connections } from '../../api/connectionCalls.ts'
import { scheduleProblem, type Schedule, type SchedulePatch } from '../../tasks/schedules.ts'

/** What the cards need from the Host. Each client sends the requests in its own way. */
export type CardCalls = {
  schedule: (id: string, signal: AbortSignal) => Promise<Schedule>
  editSchedule: (seen: Schedule, patch: SchedulePatch) => Promise<unknown>
  runSchedule: (id: string) => Promise<unknown>
  onScheduleChange: (listener: () => void) => () => void
  connections: (signal: AbortSignal) => Promise<Connections>
  /** The error code the Host answered with. */
  code: (error: unknown) => string | undefined
}

/** The chat around the cards. A card can send a message or open something; nothing here can approve. */
export type CardHost = {
  calls: CardCalls
  replies: ReadonlyMap<string, string[]>
  /** The chat is on screen. Coming back to it reads live cards again. */
  active: boolean
  /** Another message is on its way. */
  busy: boolean
  send: (text: string, tapped: number) => Promise<boolean>
  openConnections: () => void
}
export const CardContext = createContext<CardHost | undefined>(undefined)
export function useCards() {
  const host = useContext(CardContext)
  if (!host) throw Error('Card provider is required')
  return host
}

const none: string[] = []
/** What was answered to a card, and a way to answer that cannot be pressed twice. */
export function useCardReply(callId: string) {
  const { replies, busy, send } = useCards()
  const [sending, setSending] = useState(false)
  return {
    replies: replies.get(callId) ?? none, busy: busy || sending,
    reply: async (text: string, tapped: number) => {
      setSending(true)
      try { return await send(text, tapped) } finally { setSending(false) }
    },
  }
}

/** Reads what a card shows when it appears, when the chat comes back, and when `changes` says so. */
function useLive<T>(read: (signal: AbortSignal) => Promise<T>, changes?: (listener: () => void) => () => void) {
  const { active } = useCards()
  const [data, setData] = useState<T>(), [error, setError] = useState<unknown>()
  const latest = useRef<AbortController>(undefined)
  const load = useCallback(async () => {
    latest.current?.abort()
    const call = latest.current = new AbortController()
    try { const next = await read(call.signal); if (!call.signal.aborted) { setData(next); setError(undefined) } }
    catch (failure) { if (!call.signal.aborted) setError(failure ?? true) }
  }, [read])
  useEffect(() => {
    if (!active) return
    void load()
    const off = changes?.(() => { void load() })
    return () => { off?.(); latest.current?.abort() }
  }, [active, load, changes])
  return { data, error, load }
}

/** The task as the Host has it now. The card only says which one, so it cannot describe it wrongly. */
export function useScheduleCard(id: string) {
  const { calls } = useCards()
  const { data: task, error, load } = useLive(useCallback((signal: AbortSignal) => calls.schedule(id, signal), [calls, id]), calls.onScheduleChange)
  const [busy, setBusy] = useState(false), [notice, setNotice] = useState<{ text: string; failed: boolean }>()
  async function change(work: () => Promise<unknown>, done?: string) {
    setBusy(true); setNotice(undefined)
    try { await work(); if (done) setNotice({ text: done, failed: false }) }
    catch (failure) { setNotice({ text: scheduleProblem(calls.code(failure)), failed: true }) }
    await load()
    setBusy(false)
  }
  const deleted = error !== undefined && calls.code(error) === 'schedule_not_found'
  return {
    task: deleted ? undefined : task, deleted, failed: error !== undefined && !deleted, busy, notice, load,
    pause: () => task && change(() => calls.editSchedule(task, { active: task.status !== 'active' })),
    run: () => change(() => calls.runSchedule(id), 'Instructions were delivered to the chat.'),
  }
}

export function useConnectCard(id: string) {
  const { calls } = useCards()
  const { data, error, load } = useLive(useCallback((signal: AbortSignal) => calls.connections(signal), [calls]))
  const accounts = data?.connections.filter(connection => connection.service === id) ?? []
  const account = accounts.find(connection => connection.status === 'connected') ?? accounts[0]
  return { loaded: data !== undefined, failed: error !== undefined, service: data?.services.find(service => service.id === id), account, load }
}
