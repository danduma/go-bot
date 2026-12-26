import { useEffect, useMemo, useState } from 'react'
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native'
import { memoryApi, usedNotes, type UsedNote } from '../../../frontend/src/memory/memory'
import type { Controller } from '../api'
import { useLocale } from '../locale'
import { Button, edge, Hint, ink, muted, s, Sheet, SheetScroll } from '../ui'

type Props = { api: Controller; chat: string; turn: number; close: () => void; onNote: (path: string) => void
  /** Tells Kami in the chat, which learns from it. False when it could not be sent. */
  tell: (text: string, tapped: number) => Promise<boolean> }

/** The notes that entered one reply, and why. */
export function WhyThis({ api, chat, turn, close, onNote, tell }: Props) {
  const { t } = useLocale(), calls = useMemo(() => memoryApi((path, init) => api.request(path, init)), [api])
  const [used, setUsed] = useState<UsedNote[]>(), [incomplete, setIncomplete] = useState(false), [problem, setProblem] = useState(''), [busy, setBusy] = useState(false), [attempt, setAttempt] = useState(0)
  useEffect(() => {
    let open = true
    setProblem('')
    calls.recall(chat, turn).then(records => { if (open) { setUsed(usedNotes(records)); setIncomplete(records.some(record => record.result.failure)) } }, () => { if (open) setProblem('Could not load the notes.') })
    return () => { open = false }
  }, [calls, chat, turn, attempt])
  async function drop(note: UsedNote, done: () => void) {
    const tapped = performance.now()
    setBusy(true); setProblem('')
    if (await tell(t('“{title}” ({path}) is not relevant here.', { title: note.title, path: note.path }), tapped)) done()
    else { setBusy(false); setProblem('Could not send this to Kami. Try again.') }
  }
  return <Sheet title={t('Why this?')} onClose={close}>{afterClose => <SheetScroll>
    <Hint error>{t(problem)}</Hint>
    {!used ? problem ? <Button label={t('Retry')} onPress={() => setAttempt(value => value + 1)} /> : <ActivityIndicator accessibilityLabel={t('Loading…')} color={muted} />
      : used.length ? <><Hint>{t('These notes were there for this reply.')}</Hint><View>{used.map((note, index) => <View key={note.path} style={[styles.note, index > 0 && styles.next]}>
        <Pressable accessibilityRole={note.note ? 'button' : undefined} disabled={!note.note} onPress={() => afterClose(() => onNote(note.path))} style={({ pressed }) => [styles.name, pressed && s.pressed]}>
          <Text style={[styles.title, note.note && styles.link]}>{note.title}</Text><Text style={s.meta}>{t(note.reason)}</Text></Pressable>
        <Pressable accessibilityRole="button" accessibilityLabel={t('Not relevant here: {title}', { title: note.title })} disabled={busy} onPress={() => void drop(note, () => afterClose(() => {}))} style={({ pressed }) => [styles.drop, (pressed || busy) && s.pressed]}>
          <Text style={[s.caption, { textAlign: 'right' }]}>{t('Not relevant here')}</Text></Pressable>
      </View>)}</View></> : <Hint>{t('No notes were used for this reply.')}</Hint>}
    <Hint>{incomplete ? t('Some notes could not be looked up for this reply.') : ''}</Hint>
  </SheetScroll>}</Sheet>
}

const styles = StyleSheet.create({
  note: { flexDirection: 'row', alignItems: 'center', gap: 14, paddingVertical: 6 },
  next: { borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: edge },
  name: { flex: 1, minHeight: 48, justifyContent: 'center', gap: 2 },
  title: { color: ink, fontSize: 16, lineHeight: 22, fontWeight: '600' },
  link: { textDecorationLine: 'underline' },
  drop: { minHeight: 48, maxWidth: '42%', justifyContent: 'center' },
})
