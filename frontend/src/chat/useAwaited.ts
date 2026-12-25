import { useRef } from 'react'
import { awaited } from './sign'
import type { Transcript } from './transcript'

/** `awaited`, until the connection is lost. After that only a turn that really runs says that Kami is
 *  working, because a Host that restarted can leave the message in its queue. */
export function useAwaited(state: Transcript, id: string | undefined, connecting: boolean) {
  const lost = useRef<string>(undefined)
  if (connecting && id && state.queue.some(item => item.id === id)) lost.current = id
  return id !== lost.current && awaited(state, id)
}
