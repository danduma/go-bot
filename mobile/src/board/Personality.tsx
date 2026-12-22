import { useEffect, useMemo, useState } from 'react'
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native'
import { boardApi, checkInLabels } from '../../../frontend/src/board/board'
import { mergedNotice, openPersonality, savePersonality, type PersonalityEdit, type PersonalityForm } from '../../../frontend/src/board/personalityForm'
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
  const [page, setPage] = useState<PersonalityEdit>()
  const [notice, setNotice] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => {
    let open = true
    openPersonality(calls).then(next => { if (open) setPage(next) }, () => { if (open) setNotice('Could not load this page.') })
    return () => { open = false }
  }, [calls])
  if (!page) return <SheetScroll>{notice ? <Hint error>{t(notice)}</Hint> : <ActivityIndicator color={muted} />}</SheetScroll>
  const { form } = page
  const edit = (next: Partial<PersonalityForm>) => { setNotice(''); setPage({ ...page, form: { ...form, ...next } }) }
  return <SheetScroll>
    <Field label={t('Personality')} autoCapitalize="sentences" multiline editable={!busy} value={form.personality} placeholder={t('Describe how Go Bot should sound.')} onChangeText={personality => edit({ personality })} maxLength={4000} />
    <Choices label={t('Check-ins')} options={checkInLabels} value={form.checkIns} onChange={checkIns => { if (!busy) edit({ checkIns }) }} />
    <Hint>{t('What Go Bot remembers. One fact per paragraph.')}</Hint>
    <Field label={t('About you')} autoCapitalize="sentences" multiline editable={!busy} value={form.user} onChangeText={user => edit({ user })} />
    <Field label={t('Notes')} autoCapitalize="sentences" multiline editable={!busy} value={form.notes} onChangeText={notes => edit({ notes })} />
    <Hint error={notice !== mergedNotice}>{t(notice)}</Hint>
    <Button primary label={t('Save')} busy={busy} onPress={() => {
      setBusy(true); setNotice('')
      savePersonality(calls, page).then(({ merged, ...next }) => { if (!merged) { close(); return }; setPage(next); setNotice(mergedNotice); setBusy(false) }, () => { setBusy(false); setNotice('Could not save. Try again.') })
    }} />
  </SheetScroll>
}
const styles = StyleSheet.create({
  choices: { flexDirection: 'row', gap: 8 },
  choice: { flex: 1, minHeight: 44, alignItems: 'center', justifyContent: 'center', borderRadius: 22, backgroundColor: '#e9ebeb' },
  on: { backgroundColor: '#17191c' },
})
