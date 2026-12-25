import { useState } from 'react'
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native'
import { useAppCache } from '../../frontend/src/apps/cacheContext'
import { appPath, type AppRow } from '../../frontend/src/apps/bridge'
import { usePlaces } from '../../frontend/src/apps/placesContext'
import { placeText } from '../../frontend/src/apps/placeText'
import { useLocale } from './locale'
import { edge, Hint, ink, muted } from './ui'

/** Topics side by side, one of them chosen. */
export function TopicChips({ label, items, chosen, disabled, onChoose }: { label: string; items: { slug: string; title: string }[]; chosen: string; disabled?: boolean; onChoose: (slug: string) => void }) {
  return <ScrollView horizontal showsHorizontalScrollIndicator={false} keyboardShouldPersistTaps="handled" accessibilityLabel={label} style={{ flexGrow: 0 }} contentContainerStyle={{ gap: 8 }}>
    {items.map(item => <Pressable key={item.slug} accessibilityRole="button" accessibilityState={{ selected: chosen === item.slug, disabled }} disabled={disabled} onPress={() => onChoose(item.slug)}
      style={({ pressed }) => [styles.chip, chosen === item.slug && styles.chosen, (pressed || disabled) && { opacity: .6 }]}>
      <Text numberOfLines={1} style={[styles.name, chosen === item.slug && { color: ink, fontWeight: '500' }]}>{item.title}</Text>
    </Pressable>)}
  </ScrollView>
}

/** The choice of an app's topic in its menu. */
export function AppTopic({ app }: { app: AppRow }) {
  const cache = useAppCache(), places = usePlaces(), { t, language } = useLocale()
  const [topic, setTopic] = useState(app.topic ?? ''), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const topics = places.active()
  if (!topics.length && !topic) return null
  async function choose(next: string) {
    if (next === topic) return
    setBusy(true); setError('')
    try {
      await cache.request(appPath(app.id), { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ topic: next }) })
      setTopic(next)
    } catch (error) { setError((error as { status?: number })?.status === 400 ? placeText(language, 'topicMissing') : t('Could not update. Please retry.')) }
    finally { setBusy(false) }
  }
  const items = [{ slug: '', title: placeText(language, 'noTopic') }, ...topics]
  if (!items.some(item => item.slug === topic)) items.push({ slug: topic, title: places.title(topic) })
  return <View style={styles.choice}>
    <Text style={styles.label}>{placeText(language, 'topic')}</Text>
    <TopicChips label={placeText(language, 'topic')} items={items} chosen={topic} disabled={busy} onChoose={next => void choose(next)} />
    <Hint error>{error}</Hint>
  </View>
}

const styles = StyleSheet.create({
  choice: { gap: 8, paddingHorizontal: 14, paddingVertical: 8 },
  label: { color: muted, fontSize: 13 },
  chip: { minHeight: 44, maxWidth: 200, justifyContent: 'center', paddingHorizontal: 15, borderRadius: 22, borderWidth: 1, borderColor: edge },
  chosen: { borderColor: 'transparent', backgroundColor: '#e9e9ed' },
  name: { color: muted, fontSize: 14 },
})
