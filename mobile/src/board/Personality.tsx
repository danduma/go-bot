import { useEffect, useMemo, useState } from 'react'
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native'
import { boardApi, checkInLabels, type CheckIns } from '../../../frontend/src/board/board'
import type { Controller } from '../api'
import { useLocale } from '../locale'
import { Button, Field, Hint, muted, s, SheetScroll } from '../ui'

export function Choices<T extends string>({ label, options, value, onChange }: { label: string; options: Readonly<Record<T, string>>; value: T; onChange: (value: T) => void }) {
  const { t } = useLocale()
  return <View style={{ gap: 6 }}><Text style={s.caption}>{label}</Text><View accessibilityRole="radiogroup" style={styles.choices}>
    {(Object.keys(options) as T[]).map(id => <Pressable key={id} accessibilityRole="radio" accessibilityState={{ checked: value === id }} onPress={() => onChange(id)} style={[styles.choice, value === id && styles.on]}>
      <Text style={[s.caption, value === id && { color: '#fff' }]}>{t(options[id])}</Text></Pressable>)}
  </View></View>
}

export function Personality({ api, close }: { api: Controller; close: () => void }) {
  const { t } = useLocale()
  const calls = useMemo(() => boardApi((path, init) => api.request(path, init)), [api])
  const [form, setForm] = useState<{ personality: string; checkIns: CheckIns; user: string; notes: string }>()
  const [error, setError] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => {
    Promise.all([calls.load(), calls.memory()]).then(([board, memory]) => setForm({ personality: board.personality, checkIns: board.checkIns, ...memory }), () => setError('Could not load this page.'))
  }, [calls])
  if (!form) return <SheetScroll>{error ? <Hint error>{t(error)}</Hint> : <ActivityIndicator color={muted} />}</SheetScroll>
  return <SheetScroll>
    <Field label={t('Personality')} autoCapitalize="sentences" multiline value={form.personality} placeholder={t('Describe how Go Bot should sound.')} onChangeText={personality => setForm({ ...form, personality })} maxLength={4000} />
    <Choices label={t('Check-ins')} options={checkInLabels} value={form.checkIns} onChange={checkIns => setForm({ ...form, checkIns })} />
    <Hint>{t('What Go Bot remembers. One fact per paragraph.')}</Hint>
    <Field label={t('About you')} autoCapitalize="sentences" multiline value={form.user} onChangeText={user => setForm({ ...form, user })} />
    <Field label={t('Notes')} autoCapitalize="sentences" multiline value={form.notes} onChangeText={notes => setForm({ ...form, notes })} />
    <Hint error>{t(error)}</Hint>
    <Button primary label={t('Save')} busy={busy} onPress={() => {
      setBusy(true); setError('')
      Promise.all([calls.configure({ personality: form.personality, checkIns: form.checkIns }), calls.saveMemory({ user: form.user, notes: form.notes })]).then(close, () => { setBusy(false); setError('Could not save. Try again.') })
    }} />
  </SheetScroll>
}
const styles = StyleSheet.create({
  choices: { flexDirection: 'row', gap: 8 },
  choice: { flex: 1, minHeight: 44, alignItems: 'center', justifyContent: 'center', borderRadius: 22, backgroundColor: '#e9ebeb' },
  on: { backgroundColor: '#17191c' },
})
