import { useMemo, useRef, type ReactNode } from 'react'
import type { Message, Transcript } from '../chat/transcript'
import { placeCards } from './placeCards'
import { SignInCard } from './SignInSteps'
import { TaskCard } from './TaskCard'
import { useAccounts, useTasks } from './useAgents'

/** The cards of what the agents do for one chat, each below the reply that started it. */
export function useAgentCards(chat: string, replies: readonly Message[], results: Transcript['toolResults'], activeTurn: number | null) {
  const { rows } = useTasks(), { accounts } = useAccounts()
  const shown = useRef(new Set<string>())
  const tasks = useMemo(() => rows.filter(row => !row.step && row.chats.includes(chat)), [rows, chat])
  return useMemo(() => {
    const work = placeCards(tasks, replies, results, activeTurn), signIns = placeCards(accounts.map(row => ({ id: row.id, createdAt: row.signInAt })), replies, results, activeTurn, 'agent_account')
    const card = (id: string) => <TaskCard key={id} id={id} />
    // What an earlier part of the history began is shown at the end while it runs, and stays there once somebody may be reading it.
    const last = tasks.filter(row => work.last.includes(row.id) && (row.active || shown.current.has(row.id))).map(row => row.id)
    last.forEach(id => shown.current.add(id))
    return {
      after: (message: string): ReactNode => <>{signIns.after.get(message)?.map(id => <SignInCard key={id} account={id} />)}{work.after.get(message)?.map(card)}</>,
      last: last.map(card), count: tasks.length,
    }
  }, [tasks, accounts, replies, results, activeTurn])
}
