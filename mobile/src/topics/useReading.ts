import { useEffect } from 'react'
import { useTopics } from '../../../frontend/src/topics/useTopics'

/** Reports the chat as read up to `seq` while its end is on the screen. `watching` is false in the background. */
export function useReading(chat: string, seq: number, watching: boolean) {
  const topics = useTopics(), active = Boolean(chat) && watching, version = topics.snapshot()
  // After a return to the app the message can come before the count that says it is new, so each change is looked at.
  useEffect(() => { if (active) topics.watch(chat, seq) }, [topics, chat, seq, active, version])
  useEffect(() => active ? () => topics.watch('', 0) : undefined, [topics, active, chat])
}
