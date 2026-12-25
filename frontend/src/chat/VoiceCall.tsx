import { useEffect, useRef, useState } from 'react'
import { Mic, PhoneOff } from 'lucide-react'
import { HarnessAvatar } from '../HarnessAvatar'
import { useChief } from '../bots/chief'
import { useLocale } from '../locale'
import { hush, say, spokenText, useListening } from './voice'

type Phase = 'idle' | 'listening' | 'thinking' | 'speaking'
const labels = { idle: 'Tap to talk', listening: 'Listening…', thinking: 'Thinking…', speaking: 'Speaking…' } as const

const poses = { idle: 'idle', listening: 'waiting', thinking: 'thinking', speaking: 'working' } as const

/** A spoken conversation in the open chat: listen, send, read the answer, repeat. */
export function VoiceCall({ reply, busy, send, close }: { reply?: { id: string; text: string }; busy: boolean; send: (text: string) => Promise<boolean>; close: () => void }) {
  const { t, language } = useLocale()
  const { called } = useChief()
  const dialog = useRef<HTMLDialogElement>(null)
  const [phase, setPhase] = useState<Phase>('idle'), [caption, setCaption] = useState('')
  const heard = useRef(''), answered = useRef(reply?.id), sent = useRef(false), started = useRef(false), open = useRef(true)
  const listen = useListening(language, {
    onText: text => { heard.current = text; setCaption(text) },
    onProblem: message => { heard.current = ''; setCaption(t(message)); setPhase('idle') },
    onEnd: () => {
      const text = heard.current.trim()
      heard.current = ''
      if (!text || !open.current) { setPhase('idle'); return }
      setPhase('thinking'); sent.current = true; started.current = false
      void send(text).then(accepted => { if (!accepted && open.current) { sent.current = false; setPhase('idle') } })
    },
  })
  function talk() { hush(); setCaption(''); heard.current = ''; setPhase('listening'); listen.start() }
  useEffect(() => { open.current = true; dialog.current?.showModal(); talk(); return () => { open.current = false; hush() } }, [])
  useEffect(() => {
    if (!sent.current) return
    if (busy) { started.current = true; return }
    if (!started.current) return
    sent.current = false
    if (!reply || reply.id === answered.current) { setPhase('idle'); return }
    answered.current = reply.id
    const text = spokenText(reply.text)
    setCaption(text); setPhase('speaking')
    say(text, language, () => { if (open.current) talk() })
  }, [busy, reply?.id])
  return <dialog ref={dialog} className="voice-call" aria-label={t('Talk to {name}', { name: called })} onClose={close}>
    <HarnessAvatar className="voice-avatar" size={200} state={poses[phase]} />
    <p className="voice-status" role="status">{t(labels[phase])}</p>
    <p className="voice-caption">{caption}</p>
    <div className="voice-buttons">
      <button type="button" className={phase === 'listening' ? 'live' : ''} disabled={phase === 'thinking'} aria-label={t(phase === 'listening' ? 'Listening…' : 'Tap to talk')} onClick={() => phase === 'listening' ? listen.stop() : talk()}><Mic size={26} /></button>
      <button type="button" className="end" aria-label={t('End call')} onClick={() => dialog.current?.close()}><PhoneOff size={25} /></button>
    </div>
  </dialog>
}
