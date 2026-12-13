import { useCallback, useEffect, useRef, useState } from 'react'

// Feedback belongs to the current UI action, never to replayed chat history.
export function useTransientFeedback(scope: string | undefined) {
  const [message, setMessage] = useState('')
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const show = useCallback((text: string) => {
    clearTimeout(timer.current)
    setMessage(text)
    if (text) timer.current = setTimeout(() => setMessage(''), 3000)
  }, [])
  useEffect(() => {
    show('')
    return () => clearTimeout(timer.current)
  }, [scope, show])
  return [message, show] as const
}
