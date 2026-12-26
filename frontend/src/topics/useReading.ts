import { useContext, useEffect } from 'react'
import { useFocused } from '../chat/useOpened'
import { TopicsContext } from './useTopics'

/** Reports the chat as read up to `seq` while its end is on the screen, and the window has the focus. */
export function useReading(chat: string, seq: number, watching: boolean) {
  const topics = useContext(TopicsContext), focused = useFocused()
  const active = Boolean(chat) && watching && focused
  useEffect(() => { if (active) topics.watch(chat, seq) }, [topics, chat, seq, active])
  useEffect(() => active ? () => topics.watch('', 0) : undefined, [topics, active, chat])
}
