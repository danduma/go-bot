import { useAppCache, useApps, useCachedApp, useOpenApp } from '../../frontend/src/apps/cacheContext'
import { AppActionsSheet } from './AppActionsSheet'
import { AppDocument } from './AppDocument'
import { appIcon } from './appIcons'
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import type { MobileAppCache } from './apps/cache'
import { appBuildText } from './apps/strings'
import { ChangeRequest } from './apps/ChangeRequest'
import { BackHandler, Keyboard, Pressable, ScrollView, StyleSheet, Text, View, useWindowDimensions } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { Ellipsis, Pin, Store } from 'lucide-react-native'
import { Button, Hint, IconButton, ink, muted } from './ui'
import { useLocale } from './locale'
import type { AppRow } from '../../frontend/src/apps/bridge'

type Props = {
  active: boolean; bottomInset: number; selectedId?: string
  onChange: (id: string, text: string) => Promise<boolean>
  onExit: () => void; onOpen: (id: string) => void; onMarket: () => void; onCreate: () => void
}

/** The Apps tab: every app of the account, or the selected one. */
export function Apps({ active, bottomInset, selectedId, onExit, onOpen, onMarket, onCreate, onChange }: Props) {
  const cache = useAppCache()
  const [, redraw] = useState(0)
  useEffect(() => {
    if (!selectedId) return
    const unsubscribe = cache.subscribe(selectedId, () => redraw(n => n + 1))
    void cache.ensure(selectedId).catch(() => {})
    return unsubscribe
  }, [cache, selectedId])
  const inset = useSafeAreaInsets()
  const { width, height } = useWindowDimensions()
  const compact = width > height
  const { t } = useLocale()
  const list = useApps(), rows = list.rows, error = list.error ? 'Could not load apps.' : ''
  const [menu, setMenu] = useState<AppRow>()
  const selected = selectedId && !cache.isDeleted(selectedId) ? cache.get(selectedId).view?.app ?? rows?.find(row => row.id === selectedId) : undefined
  useEffect(() => setMenu(undefined), [selectedId])
  useEffect(() => {
    if (!active) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => {
      if (Keyboard.isVisible()) Keyboard.dismiss()
      else onExit()
      return true
    })
    return () => listener.remove()
  }, [active, onExit])
  const visible = rows?.filter(row => !cache.isDeleted(row.id))
  const actions = menu && <AppActionsSheet app={menu} onClose={() => setMenu(undefined)} />

  if (!selectedId) return <View style={styles.page}>
    <ScrollView testID="apps-scroll" contentContainerStyle={{ paddingTop: inset.top + 64, paddingHorizontal: 20, paddingBottom: bottomInset + 20 }}>
      <View style={styles.head}>
        <Text accessibilityRole="header" style={styles.heading}>{t('Apps')}</Text>
        <IconButton label={t('App market')} onPress={onMarket}><Store size={22} color={ink} strokeWidth={1.7} /></IconButton>
      </View>
      <Hint error>{t(error)}</Hint>
      {!visible && !error && <Hint>{t('Loading…')}</Hint>}
      {visible?.map(row => {
        const Icon = appIcon(row.type)
        return <Pressable key={row.id} accessibilityRole="button" accessibilityLabel={row.title} onLongPress={() => setMenu(row)} onPress={() => onOpen(row.id)} style={({ pressed }) => [styles.row, pressed && styles.pressed]}>
          <View style={styles.icon}><Icon size={22} color="#494949" strokeWidth={1.65} /></View>
          <Text numberOfLines={1} style={styles.name}>{row.title}</Text>
          {row.pinned ? <Pin accessibilityLabel={t('Pinned')} size={15} color={muted} /> : !row.published && <Text style={styles.status}>{t('Draft')}</Text>}
        </Pressable>
      })}
      {visible && !visible.length && <View style={styles.empty}>
        <Text style={styles.name}>{t('No apps yet.')}</Text>
        <Hint>{t('Ask Kami to build an app for you, then return here to use it.')}</Hint>
        <Button primary label={t('Create in chat')} onPress={onCreate} />
      </View>}
    </ScrollView>
    {actions}
  </View>

  return <View style={[styles.page, { paddingBottom: bottomInset }]}>
    {selected ? <>
      <View style={[styles.bar, { paddingTop: inset.top + (compact ? 2 : 10), paddingBottom: compact ? 2 : 12 }]}>
        <View style={styles.menuSlot} />
        <Text numberOfLines={1} style={styles.title}>{selected.title}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('App actions')} onPress={() => setMenu(selected)}
          style={({ pressed }) => [styles.more, (pressed || menu) && styles.pressed]}>
          <Ellipsis size={23} color={ink} strokeWidth={1.7} />
        </Pressable>
      </View>
      <Hint error>{t(error)}</Hint>
      {!selected.published ? <Hint>{t('This app is waiting for its first publication.')}</Hint>
        : <CachedDocument id={selected.id} paused={!active} />}
      <ChangeRequest key={selected.id} send={text => onChange(selected.id, text)} />
    </> : <View style={{ paddingTop: inset.top + 74, paddingHorizontal: 20 }}><Hint error={!!error}>{t(error || 'Loading…')}</Hint></View>}
    {actions}
  </View>
}

const styles = StyleSheet.create({
  page: { flex: 1, backgroundColor: '#fff' },
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: 44, marginBottom: 8 },
  heading: { color: ink, fontSize: 28, lineHeight: 36, fontWeight: '600', letterSpacing: -.5 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 13, minHeight: 62, borderRadius: 16 },
  icon: { width: 42, height: 42, borderRadius: 14, alignItems: 'center', justifyContent: 'center', backgroundColor: '#f6f6f7' },
  name: { flexShrink: 1, flexGrow: 1, color: ink, fontSize: 16, lineHeight: 23, fontWeight: '500', letterSpacing: -.25 },
  status: { color: muted, fontSize: 13 },
  empty: { gap: 12, paddingTop: 12 },
  bar: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 16, borderBottomWidth: .5, borderBottomColor: '#e9e9e9' },
  menuSlot: { width: 44, height: 44 },
  title: { flex: 1, color: ink, fontSize: 17, fontWeight: '500', letterSpacing: -.25 },
  more: { width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center' },
  pressed: { backgroundColor: '#f1f1f1' },
})

function CachedDocument({ id, paused }: { id: string; paused: boolean }) {
  const cache = useAppCache() as MobileAppCache
  const entry = useCachedApp(id), { t, language } = useLocale()
  const subscribe = useCallback((fn: () => void) => cache.builds.subscribe(id, fn), [cache, id])
  const local = useSyncExternalStore(subscribe, () => cache.builds.get(id))
  useOpenApp(id)
  useEffect(() => {
    void cache.visit(id).catch(() => {})
    return cache.builds.hold(id)
  }, [cache, id])
  const request = useMemo(() => cache.pageRequest(id), [cache, id, local.build])
  return <View style={{ flex: 1 }}>
    {local.progress && <Hint>{appBuildText(language, 'downloading') + ' ' + Math.min(100, Math.round(local.progress.loaded * 100 / Math.max(1, local.progress.total))) + '%'}</Hint>}
    {local.ready && <Button label={appBuildText(language, 'ready')} onPress={() => void cache.builds.activate(id).catch(() => {})} />}
    {local.folder && entry.view?.html ? <AppDocument key={id + ':' + local.build} id={id} build={local.build} folder={local.folder} paused={paused} html={entry.view.html} request={request} />
      : <View><Hint error={entry.error || local.error}>{t(entry.error || local.error ? 'Could not open app.' : 'Loading…')}</Hint>{(entry.error || local.error) && <Button label={t('Retry')} onPress={() => void cache.visit(id).catch(() => {})} />}</View>}
  </View>
}
