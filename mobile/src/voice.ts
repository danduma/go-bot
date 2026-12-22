import { useEffect, useRef, useState } from 'react'
import * as Speech from 'expo-speech'
import { ExpoSpeechRecognitionModule, useSpeechRecognitionEvent } from 'expo-speech-recognition'
import { splitReplies } from '../../frontend/src/chat/replies'
import { plainText } from './backgroundWork'

export const spokenText = (markdown: string) => plainText(splitReplies(markdown).text).replace(/https?:\/\/\S+/g, '').replace(/[•#>|]/g, ' ').trim()

type Listener = { onText: (text: string, final: boolean) => void; onEnd: () => void; onProblem: (message: string) => void }

/** One spoken phrase at a time. Android decides when the speaker has finished. */
export function useListening(language: string, listener: Listener) {
  const [listening, setListening] = useState(false)
  const owner = useRef(false), current = useRef(listener)
  current.current = listener
  useSpeechRecognitionEvent('result', event => { if (owner.current) current.current.onText(event.results[0]?.transcript ?? '', event.isFinal) })
  useSpeechRecognitionEvent('error', event => {
    if (!owner.current || ['aborted', 'no-speech', 'speech-timeout'].includes(event.error)) return
    current.current.onProblem(event.error === 'not-allowed' ? 'Allow microphone access to talk to Go Bot.' : 'Voice is not available on this device.')
  })
  useSpeechRecognitionEvent('end', () => { if (!owner.current) return; owner.current = false; setListening(false); current.current.onEnd() })
  async function start() {
    if (owner.current) return
    try {
      if (!ExpoSpeechRecognitionModule.isRecognitionAvailable()) { current.current.onProblem('Voice is not available on this device.'); return }
      if (!(await ExpoSpeechRecognitionModule.requestPermissionsAsync()).granted) { current.current.onProblem('Allow microphone access to talk to Go Bot.'); return }
      owner.current = true; setListening(true)
      ExpoSpeechRecognitionModule.start({ lang: language, interimResults: true, continuous: false, addsPunctuation: true })
    } catch { owner.current = false; setListening(false); current.current.onProblem('Voice is not available on this device.') }
  }
  function stop() { if (owner.current) ExpoSpeechRecognitionModule.stop() }
  function cancel() { if (owner.current) { owner.current = false; setListening(false); ExpoSpeechRecognitionModule.abort() } }
  useEffect(() => cancel, [])
  return { listening, start, stop, cancel }
}

export function say(text: string, language: string, done: () => void) {
  void Speech.stop()
  if (!text) { done(); return }
  Speech.speak(text.slice(0, Speech.maxSpeechInputLength), { language, onDone: done, onStopped: () => {}, onError: done })
}
export const hush = () => { void Speech.stop() }
