import { useMemo, useRef } from 'react'
import type { Message, Transcript } from '../chat/transcript'
import { placeCards } from './placeCards'
import { useAccounts, useTasks } from './useAgents'

/** What the agents do for one chat, by the reply that started it. `last` are the tasks that stand at the end. */
export function useChatWork(chat: string, replies: readonly Message[], results: Transcript['toolResults'], activeTurn: number | null) {
  const { rows } = useTasks(), { accounts } = useAccounts()
  const shown = useRef(new Set<string>())
  const tasks = useMemo(() => rows.filter(row => !row.step && row.chats.includes(chat)), [rows, chat])
  return useMemo(() => {
    const work = placeCards(tasks, replies, results, activeTurn), signIns = placeCards(accounts.map(row => ({ id: row.id, createdAt: row.signInAt })), replies, results, activeTurn, 'agent_account')
    // What an earlier part of the history began is shown at the end while it runs, and stays there once somebody may be reading it.
    const last = tasks.filter(row => work.last.includes(row.id) && (row.active || shown.current.has(row.id))).map(row => row.id)
    last.forEach(id => shown.current.add(id))
    return { tasks: work.after, signIns: signIns.after, last, count: tasks.length }
  }, [tasks, accounts, replies, results, activeTurn])
}
