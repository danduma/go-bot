import { useEffect, useRef, useState } from 'react'
import * as Speech from 'expo-speech'
import { ExpoSpeechRecognitionModule, useSpeechRecognitionEvent } from 'expo-speech-recognition'
import type { Controller } from './api'
import { captureVoice } from './voiceCapture'
import { DeviceTranscript, DictationStream, readSpeech, speechPath, voiceProblem, type SpeechSettings } from '../../frontend/src/chat/voiceStream'
export { spokenText } from '../../frontend/src/chat/plainText'

type Listener = { onText: (text: string, final: boolean) => void; onEnd: () => void; onProblem: (message: string) => void }
export function useListening(language: string, listener: Listener, options?: { api?: Controller; hints?: string[] }) {
  const [listening, setListening] = useState(false)
  const owner = useRef(false), wanted = useRef(false), attempt = useRef(0), current = useRef(listener)
  const active = useRef<{ stop(): void; cancel(): void } | undefined>(undefined)
  const transcript = useRef(new DeviceTranscript())
  current.current = listener
  function cancel() {
    attempt.current++; wanted.current = false; const old = active.current; active.current = undefined
    if (owner.current) { owner.current = false; ExpoSpeechRecognitionModule.abort() }
    old?.cancel(); setListening(false)
  }
  function problem(message = voiceProblem) { cancel(); current.current.onProblem(message) }
  function end() { active.current = undefined; setListening(false); current.current.onEnd() }
  const deviceStart = () => ExpoSpeechRecognitionModule.start({ lang: language, interimResults: true, continuous: true, addsPunctuation: true, contextualStrings: options?.hints })
  useSpeechRecognitionEvent('result', event => {
    if (owner.current) current.current.onText(transcript.current.update(event.results[0]?.transcript ?? '', event.isFinal), event.isFinal)
  })
  useSpeechRecognitionEvent('error', event => {
    if (!owner.current || ['aborted', 'no-speech', 'speech-timeout'].includes(event.error)) return
    problem(event.error === 'not-allowed' ? 'Allow microphone access to talk to Kami.' : voiceProblem)
  })
  useSpeechRecognitionEvent('end', () => {
    if (!owner.current) return
    transcript.current.endPhrase()
    if (wanted.current) { try { deviceStart() } catch { problem() } }
    else { owner.current = false; end() }
  })
  async function start() {
    if (active.current) return
    const own = ++attempt.current, life = new AbortController()
    const alive = () => attempt.current === own
    active.current = { stop: () => { cancel(); current.current.onEnd() }, cancel: () => life.abort() }
    try {
      const settings = options?.api ? await options.api.request<SpeechSettings>(speechPath + '/settings', { signal: life.signal }) : { source: 'device' }
      if (!alive()) return
      if (settings.source === 'device') {
        if (!ExpoSpeechRecognitionModule.isRecognitionAvailable()) { problem(); return }
        if (!(await ExpoSpeechRecognitionModule.requestPermissionsAsync()).granted) { if (alive()) problem('Allow microphone access to talk to Kami.'); return }
        if (!alive()) return
        transcript.current = new DeviceTranscript(); owner.current = true; wanted.current = true
        active.current = { stop: () => { wanted.current = false; ExpoSpeechRecognitionModule.stop() }, cancel: () => life.abort() }
        deviceStart(); setListening(true); return
      }
      if (!(await ExpoSpeechRecognitionModule.requestMicrophonePermissionsAsync()).granted) { if (alive()) problem('Allow microphone access to talk to Kami.'); return }
      if (!alive()) return
      const query = new URLSearchParams({ language, hints: (options?.hints ?? []).join('\n') })
      const stream = new DictationStream(async (chunk, emit) => {
        const response = await options!.api!.response(speechPath + '/transcribe?' + query, { method: 'POST', headers: { 'Content-Type': 'audio/wav' }, body: chunk, signal: life.signal })
        await readSpeech(response, emit)
      }, text => { if (alive()) current.current.onText(text, false) })
      const capture = await captureVoice(chunk => {
        stream.push(chunk); void stream.check().catch(() => { if (alive()) problem() })
      }, () => { if (alive()) problem() })
      if (!alive()) { void capture.cancel(); stream.cancel(); return }
      let stopping = false
      active.current = {
        cancel: () => { life.abort(); stream.cancel(); void capture.cancel().catch(() => {}) },
        stop: () => {
          if (stopping) return
          stopping = true
          void capture.stop().then(() => stream.stop()).then(() => { if (alive()) end() }, () => { if (alive()) problem() })
        },
      }
      setListening(true)
    } catch { if (alive()) problem() }
  }
  useEffect(() => cancel, [])
  return { listening, start, stop: () => active.current?.stop(), cancel }
}

export function say(text: string, language: string, done: () => void) {
  void Speech.stop()
  if (!text) { done(); return }
  Speech.speak(text.slice(0, Speech.maxSpeechInputLength), { language, onDone: done, onStopped: () => {}, onError: done })
}
export const hush = () => { void Speech.stop() }
