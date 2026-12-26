import { useEffect, useRef, useState } from 'react'
import { Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native'
import { Mic, PhoneOff } from 'lucide-react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import type { BotState } from '../../frontend/src/bots/bits'
import { ChiefBit } from './Bit'
import type { Controller } from './api'
import { useLocale } from './locale'
import { ink, muted, s } from './ui'
import { hush, say, spokenText, useListening } from './voice'

type Phase = 'idle' | 'listening' | 'thinking' | 'speaking'
const labels = { idle: 'Tap to talk', listening: 'Listening…', thinking: 'Thinking…', speaking: 'Speaking…' } as const
const poses: Record<Phase, BotState> = { idle: 'idle', listening: 'waiting', thinking: 'thinking', speaking: 'working' }

/** A spoken conversation in the open chat: listen, send, read the answer, repeat. */
export function VoiceCall({ api, main, reply, busy, send, close }: {
  api: Controller; /** In the main chat, where it takes other shapes. */ main: boolean; reply: { id: string; text: string } | undefined; busy: boolean; send: (text: string) => Promise<boolean>; close: () => void
}) {
  const { t, language } = useLocale()
  const inset = useSafeAreaInsets()
  const [phase, setPhase] = useState<Phase>('idle'), [caption, setCaption] = useState(''), [problem, setProblem] = useState('')
  const heard = useRef(''), answered = useRef(reply?.id), sent = useRef(false), started = useRef(false), open = useRef(true)
  const listen = useListening(language, {
    onText: text => { heard.current = text; setCaption(text) },
    onProblem: message => { setProblem(message); setPhase('idle') },
    onEnd: () => {
      const text = heard.current.trim()
      heard.current = ''
      if (!text || !open.current) { setPhase('idle'); return }
      setPhase('thinking'); sent.current = true; started.current = false
      void send(text).then(accepted => { if (!accepted && open.current) { sent.current = false; setPhase('idle') } })
    },
  }, { api })
  function talk() { hush(); setProblem(''); setCaption(''); heard.current = ''; setPhase('listening'); void listen.start() }
  useEffect(() => { open.current = true; talk(); return () => { open.current = false; hush() } }, [])
  useEffect(() => {
    if (!sent.current) return
    if (busy) { started.current = true; return }
    if (!started.current) return
    if (!reply || reply.id === answered.current) { sent.current = false; setPhase('idle'); return }
    sent.current = false; answered.current = reply.id
    const text = spokenText(reply.text)
    setCaption(text); setPhase('speaking')
    say(text, language, () => { if (open.current) talk() })
  }, [busy, reply])
  function press() { if (phase === 'listening') listen.stop(); else if (phase !== 'thinking') talk() }
  return <Modal visible animationType="fade" onRequestClose={close}>
    <View style={[styles.page, { paddingTop: inset.top + 40, paddingBottom: inset.bottom + 28 }]}>
      <ChiefBit state={poses[phase]} shifts={main} size={220} />
      <Text accessibilityLiveRegion="polite" style={styles.status}>{t(labels[phase])}</Text>
      <ScrollView style={{ flex: 1, alignSelf: 'stretch' }} contentContainerStyle={{ paddingHorizontal: 28 }}><Text style={styles.caption}>{problem ? t(problem) : caption}</Text></ScrollView>
      <View style={{ flexDirection: 'row', gap: 32 }}>
        <Pressable accessibilityRole="button" accessibilityLabel={t(phase === 'listening' ? 'Listening…' : 'Tap to talk')} disabled={phase === 'thinking'} onPress={press} style={({ pressed }) => [styles.button, phase === 'listening' && styles.live, (pressed || phase === 'thinking') && s.pressed]}><Mic size={30} color={phase === 'listening' ? '#fff' : ink} /></Pressable>
        <Pressable accessibilityRole="button" accessibilityLabel={t('End call')} onPress={close} style={({ pressed }) => [styles.button, { backgroundColor: '#a54343' }, pressed && s.pressed]}><PhoneOff size={28} color="#fff" /></Pressable>
      </View>
    </View>
  </Modal>
}
const styles = StyleSheet.create({
  page: { flex: 1, alignItems: 'center', gap: 20, backgroundColor: '#fff' },
  status: { color: muted, fontSize: 17, fontWeight: '600' },
  caption: { color: ink, fontSize: 21, lineHeight: 31, textAlign: 'center' },
  button: { width: 76, height: 76, borderRadius: 38, alignItems: 'center', justifyContent: 'center', backgroundColor: '#e9ebeb' },
  live: { backgroundColor: '#3e6a52' },
})
