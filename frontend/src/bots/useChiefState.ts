import { useRef } from 'react'
import type { Transcript } from '../chat/transcript'
import { chiefState, hasReply } from './looks'

/** What the chief of staff is doing in one chat. */
export function useChiefState(session: string, transcript: Transcript, pending = false) {
  const seen = useRef({ session, turn: transcript.activeTurn, received: false, finished: false })
  if (seen.current.session !== session) seen.current = { session, turn: transcript.activeTurn, received: false, finished: false }
  if (seen.current.turn !== transcript.activeTurn) {
    const finished = transcript.activeTurn === null && transcript.completedTurns?.at(-1) === seen.current.turn
    seen.current = { session, turn: transcript.activeTurn, received: false, finished }
  }
  if (hasReply(transcript)) seen.current.received = true
  const state = chiefState(transcript, pending, seen.current.received)
  return state === 'idle' && seen.current.finished ? 'done' : state
}
