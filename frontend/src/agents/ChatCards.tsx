import { useMemo, type ReactNode } from 'react'
import type { Message, Transcript } from '../chat/transcript'
import { SignInCard } from './SignInSteps'
import { TaskCard } from './TaskCard'
import { useChatWork } from './useChatWork'

/** The cards of what the agents do for one chat, each below the reply that started it. */
export function useAgentCards(chat: string, replies: readonly Message[], results: Transcript['toolResults'], activeTurn: number | null) {
  const work = useChatWork(chat, replies, results, activeTurn)
  return useMemo(() => {
    const card = (id: string) => <TaskCard key={id} id={id} />
    return {
      after: (message: string): ReactNode => <>{work.signIns.get(message)?.map(id => <SignInCard key={id} account={id} />)}{work.tasks.get(message)?.map(card)}</>,
      last: work.last.map(card), count: work.count,
    }
  }, [work])
}
