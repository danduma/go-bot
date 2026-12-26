import { useEffect, useState } from 'react'
import { boardClient } from '../board/client'

/** Whether an owner who was reminded still has not used Kami. Asks each time the unused chat
 *  comes into view, since they may have connected an account in between. */
export function useFirstReminder(userId: string, shown: boolean) {
  const [due, setDue] = useState(false)
  useEffect(() => {
    if (!shown) return
    const call = new AbortController()
    boardClient(userId).calls.reminder(call.signal).then(answer => answer.due, () => false)
      .then(next => { if (!call.signal.aborted) setDue(next) })
    return () => call.abort()
  }, [userId, shown])
  return due
}
