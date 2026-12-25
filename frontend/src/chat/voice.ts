import { platform } from '../platform'
import { request } from '../api/controller'
import { useEffect, useRef, useState } from 'react'
import { captureVoice } from './voiceCapture'
import { DictationStream, joinSpeech, readSpeech, speechPath, voiceProblem, type SpeechSettings } from './voiceStream'
export { spokenText } from './plainText'

type Recognition = {
  lang: string; interimResults: boolean; continuous: boolean; start(): void; stop(): void; abort(): void
  onresult: ((event: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null
  onerror: ((event: { error: string }) => void) | null; onend: (() => void) | null
}
const Engine = typeof window === 'undefined' ? undefined
  : (window as unknown as Record<string, (new () => Recognition) | undefined>).SpeechRecognition ?? (window as unknown as Record<string, (new () => Recognition) | undefined>).webkitSpeechRecognition
export const voiceAvailable = typeof window !== 'undefined' && window.isSecureContext && (Boolean(Engine) || Boolean(navigator.mediaDevices?.getUserMedia))
type Listener = { onText: (text: string) => void; onEnd: () => void; onProblem: (message: string) => void }

export function useListening(language: string, listener: Listener, options?: { userId?: string; hints?: string[] }) {
  const [listening, setListening] = useState(false)
  const active = useRef<{ stop(): void; cancel(): void } | undefined>(undefined)
  const current = useRef(listener), attempt = useRef(0)
  current.current = listener
  function cancel() { attempt.current++; const old = active.current; active.current = undefined; old?.cancel(); setListening(false) }
  async function start() {
    if (active.current) return
    const own = ++attempt.current, life = new AbortController()
    const alive = () => attempt.current === own
    active.current = { stop: () => { cancel(); current.current.onEnd() }, cancel: () => life.abort() }
    const problem = (message = voiceProblem) => { if (alive()) { cancel(); current.current.onProblem(message) } }
    const end = () => { if (alive()) { active.current = undefined; setListening(false); current.current.onEnd() } }
    try {
      const settings = await request<SpeechSettings>(speechPath + '/settings', { signal: life.signal }, options?.userId)
      if (!alive()) return
      if (settings.source === 'device') {
        if (!Engine || platform.desktop) { problem(); return }
        let wanted = true, committed = '', phrase = ''
        const recognition = new Engine()
        recognition.lang = language; recognition.interimResults = true; recognition.continuous = true
        recognition.onresult = event => {
          if (!alive()) return
          // The browser puts any spaces its results need into the results.
          phrase = Array.from(event.results, result => result[0].transcript).join('')
          current.current.onText(joinSpeech(committed, phrase))
        }
        recognition.onerror = event => {
          if (alive() && !['aborted', 'no-speech'].includes(event.error)) problem(event.error === 'not-allowed' ? 'Allow microphone access to talk to Kami.' : voiceProblem)
        }
        recognition.onend = () => {
          if (!alive()) return
          committed = joinSpeech(committed, phrase); phrase = ''
          if (wanted) { try { recognition.start() } catch { problem() } } else end()
        }
        active.current = { stop: () => { wanted = false; recognition.stop() }, cancel: () => { wanted = false; life.abort(); recognition.abort() } }
        recognition.start(); setListening(true)
        return
      }
      const query = new URLSearchParams({ language, hints: (options?.hints ?? []).join('\n') })
      const stream = new DictationStream(async (chunk, emit) => {
        const response = await fetch(speechPath + '/transcribe?' + query, {
          method: 'POST', body: chunk, signal: life.signal,
          headers: { 'Content-Type': 'audio/wav', ...(options?.userId && { 'X-User-ID': options.userId }), 'X-Kami-Controller-Origin': platform.origin() },
        })
        await readSpeech(response, emit)
      }, text => { if (alive()) current.current.onText(text) })
      const capture = await captureVoice(chunk => {
        stream.push(chunk)
        // Observe provider failures while the microphone is still open.
        void stream.check().catch(() => problem())
      })
      if (!alive()) { capture.cancel(); stream.cancel(); return }
      let stopping = false
      active.current = {
        cancel: () => { life.abort(); stream.cancel(); capture.cancel() },
        stop: () => {
          if (stopping) return
          stopping = true; capture.stop()
          void stream.stop().then(end, () => problem())
        },
      }
      setListening(true)
    } catch (error) { if (alive()) problem(error instanceof DOMException && error.name === 'NotAllowedError' ? 'Allow microphone access to talk to Kami.' : voiceProblem) }
  }
  useEffect(() => cancel, [])
  return { listening, start, stop: () => active.current?.stop(), cancel }
}

export function say(text: string, language: string, done: () => void) {
  speechSynthesis.cancel()
  const speech = new SpeechSynthesisUtterance(text)
  speech.lang = language; speech.onend = done
  speech.onerror = event => { if (event.error !== 'canceled' && event.error !== 'interrupted') done() }
  speechSynthesis.speak(speech)
}
export const hush = () => speechSynthesis.cancel()
