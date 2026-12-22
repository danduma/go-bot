import { platform } from '../platform'
import { useEffect, useRef, useState } from 'react'
export { spokenText } from './plainText'

// Speech recognition is not in TypeScript's DOM library yet.
type Recognition = {
  lang: string; interimResults: boolean; start(): void; stop(): void; abort(): void
  onresult: ((event: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null
  onerror: ((event: { error: string }) => void) | null; onend: (() => void) | null
}
const Engine = typeof window === 'undefined' ? undefined
  : (window as unknown as Record<string, (new () => Recognition) | undefined>).SpeechRecognition ?? (window as unknown as Record<string, (new () => Recognition) | undefined>).webkitSpeechRecognition
// Electron has no speech recognition service behind the browser interface.
export const voiceAvailable = !platform.desktop && Boolean(Engine) && typeof window !== 'undefined' && window.isSecureContext

type Listener = { onText: (text: string) => void; onEnd: () => void; onProblem: (message: string) => void }
export function useListening(language: string, listener: Listener) {
  const [listening, setListening] = useState(false)
  const active = useRef<Recognition>(undefined), current = useRef(listener)
  current.current = listener
  function start() {
    if (!Engine || active.current) return
    const recognition = new Engine()
    active.current = recognition
    recognition.lang = language; recognition.interimResults = true
    recognition.onresult = event => { if (active.current === recognition) current.current.onText(Array.from(event.results, result => result[0].transcript).join('')) }
    recognition.onerror = event => {
      if (active.current === recognition && !['aborted', 'no-speech'].includes(event.error)) current.current.onProblem(event.error === 'not-allowed' ? 'Allow microphone access to talk to Go Bot.' : 'Voice is not available on this device.')
    }
    recognition.onend = () => { if (active.current !== recognition) return; active.current = undefined; setListening(false); current.current.onEnd() }
    try { recognition.start(); setListening(true) } catch { active.current = undefined; current.current.onProblem('Voice is not available on this device.') }
  }
  function stop() { active.current?.stop() }
  function cancel() { const recognition = active.current; active.current = undefined; setListening(false); recognition?.abort() }
  useEffect(() => cancel, [])
  return { listening, start, stop, cancel }
}

export function say(text: string, language: string, done: () => void) {
  speechSynthesis.cancel()
  const speech = new SpeechSynthesisUtterance(text)
  speech.lang = language; speech.onend = done
  speech.onerror = event => { if (event.error !== 'canceled' && event.error !== 'interrupted') done() }
  speechSynthesis.speak(speech)
}
export const hush = () => speechSynthesis.cancel()
