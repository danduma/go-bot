import { useAppCache, useApps } from '../../frontend/src/apps/cacheContext'
import { AppActionsSheet } from './AppActionsSheet'
import { AppIcon } from './appIcons'
import { Bell } from './agents/Bell'
import { TopicChips } from './AppTopic'
import { useChief } from './Bit'
import { usePlaces } from '../../frontend/src/apps/placesContext'
import { placeText } from '../../frontend/src/apps/placeText'
import { useEffect, useState } from 'react'
import { BackHandler, Keyboard, Pressable, ScrollView, StyleSheet, Text, TextInput, useWindowDimensions, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { Pin, Search, Store } from 'lucide-react-native'
import { Button, Hint, IconButton, ink, muted, s } from './ui'
import { useLocale } from './locale'
import type { AppRow } from '../../frontend/src/apps/bridge'
import { useTopics } from '../../frontend/src/topics/useTopics'
import { UnreadMark } from './topics/ChatRow'

type Props = {
  active: boolean; bottomInset: number
  onExit: () => void; onOpen: (id: string) => void; onMarket: () => void
  /** Begins a request for a new app in a topic's chat, or in the main chat. */
  onAsk: (text: string, topic?: string) => void
}

/** The Apps tab: every app of the account. An opened one is in OpenApps. */
export function Apps({ active, bottomInset, onExit, onOpen, onMarket, onAsk }: Props) {
  const cache = useAppCache()
  const inset = useSafeAreaInsets()
  const { t, language } = useLocale()
  const list = useApps(), rows = list.rows, error = list.error ? 'Could not load apps.' : ''
  const [menu, setMenu] = useState<AppRow>()
  useEffect(() => {
    if (!active) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => {
      if (Keyboard.isVisible()) Keyboard.dismiss()
      else onExit()
      return true
    })
    return () => listener.remove()
  }, [active, onExit])
  const chats = useTopics(), places = usePlaces(), topics = places.active(), { called } = useChief()
  const [query, setQuery] = useState(''), [wantedTopic, setTopic] = useState('')
  // An archived topic takes its filter with it.
  const topic = topics.some(item => item.slug === wantedTopic) ? wantedTopic : ''
  const { width } = useWindowDimensions(), columns = Math.max(3, Math.floor((width - 24) / 120))
  const visible = rows?.filter(row => !cache.isDeleted(row.id) && (!topic || row.topic === topic) && row.title.toLocaleLowerCase().includes(query.toLocaleLowerCase().trim()))
  const actions = menu && <AppActionsSheet app={menu} onClose={() => setMenu(undefined)} />

  return <View style={styles.page}>
    <ScrollView testID="apps-scroll" keyboardShouldPersistTaps="handled" contentContainerStyle={{ gap: 12, paddingTop: inset.top + 64, paddingHorizontal: 20, paddingBottom: bottomInset + 20 }}>
      <View style={styles.head}>
        <Text accessibilityRole="header" style={styles.heading}>{t('Apps')}</Text>
        <View style={s.row}><IconButton label={t('App market')} onPress={onMarket}><Store size={22} color={ink} strokeWidth={1.7} /></IconButton><Bell /></View>
      </View>
      <View style={styles.search}><Search size={18} color={muted} />
        <TextInput value={query} onChangeText={setQuery} placeholder={t('Search apps')} accessibilityLabel={t('Search apps')} placeholderTextColor={muted} autoCorrect={false} returnKeyType="search" clearButtonMode="while-editing" style={styles.query} />
      </View>
      {topics.length > 0 && <TopicChips label={placeText(language, 'filter')} items={[{ slug: '', title: placeText(language, 'all') }, ...topics]} chosen={topic} onChoose={setTopic} />}
      <Button primary label={placeText(language, 'ask', called)} onPress={() => onAsk(placeText(language, 'draft'), topic || undefined)} />
      <Hint error>{t(error)}</Hint>
      {!visible && !error && <Hint>{t('Loading…')}</Hint>}
      {!!visible?.length && <View style={styles.grid}>{visible.map(row => <Pressable key={row.id} accessibilityRole="button" accessibilityLabel={[row.title, row.tile, row.chat && chats.unread(row.chat) > 0 && t('Unread messages: {count}', { count: chats.unread(row.chat) })].filter(Boolean).join(', ')} onLongPress={() => setMenu(row)} onPress={() => onOpen(row.id)}
        accessibilityActions={[{ name: 'longpress', label: t('App actions') }]} onAccessibilityAction={() => setMenu(row)} style={({ pressed }) => [styles.app, { width: `${100 / columns}%` }, pressed && styles.pressed]}>
        <View><AppIcon app={row} box={58} size={26} />{!!row.chat && <View style={styles.unread}><UnreadMark count={chats.unread(row.chat)} /></View>}</View>
        <Text numberOfLines={2} style={styles.name}>{row.title}</Text>
        {!!row.tile && <Text numberOfLines={1} style={styles.status}>{row.tile}</Text>}
        {row.pinned ? <Pin accessibilityLabel={t('Pinned')} size={13} color={muted} style={styles.mark} /> : !row.published && <Text style={styles.status}>{t('Draft')}</Text>}
      </Pressable>)}</View>}
      {visible && !visible.length && <Hint>{topic && !query.trim() ? placeText(language, 'empty') : t(rows?.length ? 'No matching apps.' : 'No apps yet.')}</Hint>}
    </ScrollView>
    {actions}
  </View>
}

const styles = StyleSheet.create({
  page: { flex: 1, backgroundColor: '#fff' },
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: 44 },
  heading: { color: ink, fontSize: 28, lineHeight: 36, fontWeight: '600', letterSpacing: -.5 },
  search: { flexDirection: 'row', alignItems: 'center', gap: 9, minHeight: 46, paddingHorizontal: 14, borderRadius: 16, backgroundColor: '#f5f5f6' },
  query: { flex: 1, minHeight: 46, paddingVertical: 0, color: ink, fontSize: 16 },
  grid: { flexDirection: 'row', flexWrap: 'wrap', marginHorizontal: -8 },
  app: { alignItems: 'center', gap: 5, paddingHorizontal: 6, paddingVertical: 13, borderRadius: 18 },
  name: { color: ink, fontSize: 14, lineHeight: 19, fontWeight: '500', textAlign: 'center' },
  status: { color: muted, fontSize: 12, lineHeight: 16 },
  unread: { position: 'absolute', top: -6, right: -8 },
  mark: { position: 'absolute', top: 9, left: 10 },
  pressed: { backgroundColor: '#f1f1f1' },
})
