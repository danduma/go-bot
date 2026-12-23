import { useSpaceCache, useCachedSpace } from '../../frontend/src/spaces/cacheContext'
import { SpaceActionsSheet } from './SpaceActionsSheet'
import { SpaceDocument } from './SpaceDocument'
import { useEffect, useMemo, useState } from 'react'
import { BackHandler, Keyboard, Pressable, ScrollView, Text, View, useWindowDimensions } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { ArrowLeft, Ellipsis } from 'lucide-react-native'
import type { Controller } from './api'
import { Button, Hint, ink, Panel, type PageChrome } from './ui'
import { useLocale } from './locale'
import type { SpaceRow } from '../../frontend/src/spaces/bridge'

export function Spaces({
  api,
  active,
  onExit,
  header,
  navigation,
  bottomInset,
  selectedId,
  sidebar
}: PageChrome & { api: Controller; active: boolean; onExit: () => void; selectedId?: string; sidebar?: boolean }) {
  const cache = useSpaceCache()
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
  const { t } = useLocale(),
    [rows, setRows] = useState<SpaceRow[]>([]),
    [localSelected, setSelected] = useState<SpaceRow>(),
    [error, setError] = useState(''),
    [version, setVersion] = useState(0)
  const selected = selectedId && !cache.isDeleted(selectedId) ? cache.get(selectedId).view?.space ?? rows.find(row => row.id === selectedId) : localSelected && !cache.isDeleted(localSelected.id) ? localSelected : undefined
  const [menu, setMenu] = useState<SpaceRow>()
  useEffect(() => setMenu(undefined), [selected?.id])
  useEffect(() => {
    if (!active) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => {
      if (Keyboard.isVisible()) {
        Keyboard.dismiss()
        return true
      }
      if (!selected) {
        onExit()
        return true
      }
      if (sidebar) onExit()
      else setSelected(undefined)
      return true
    })
    return () => listener.remove()
  }, [active, selected?.id, onExit, sidebar])
  useEffect(() => cache.subscribe('@spaces', () => {
    setRows(items => items.filter(row => !cache.isDeleted(row.id)))
    if (selectedId && cache.isDeleted(selectedId)) onExit()
    if (localSelected && cache.isDeleted(localSelected.id)) setSelected(undefined)
    setVersion(v => v + 1)
  }), [cache, selectedId, localSelected, onExit])
  const request = cache.request
  useEffect(() => {
    if (!active) return
    let live = true
    async function load() {
      try {
        const result = await request<SpaceRow[]>('/v1/spaces')
        if (live) {
          setRows(result)
          setSelected((current) => (current ? result.find((row) => row.id === current.id) : undefined))
          setError('')
        }
      } catch {
        if (live) setError('Could not load spaces.')
      }
    }
    void load()
    const timer = setInterval(load, 10000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [active, request, version])
  return (
    <View style={{ flex: 1, paddingBottom: selected ? bottomInset : 0 }}>
      {selected ? (
        <>
          <View style={{ paddingTop: inset.top + (compact ? 2 : 10), paddingHorizontal: 16, paddingBottom: compact ? 2 : 12, borderBottomWidth: .5, borderBottomColor: '#e9e9e9', backgroundColor: '#fff' }}>
            <View style={{ flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 44 }}>
              {sidebar ? <View style={{ width: 44, height: 44 }} /> : <Pressable accessibilityRole="button" accessibilityLabel={t('Back')}
                onPress={() => { setSelected(undefined); setError('') }}
                style={({ pressed }) => ({ width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center', backgroundColor: pressed ? '#f1f1f1' : '#f6f6f6' })}>
                <ArrowLeft size={22} color={ink} strokeWidth={1.65} />
              </Pressable>}
              <Text numberOfLines={1} style={{ flex: 1, color: ink, fontSize: 17, fontWeight: '500', letterSpacing: -.25 }}>{selected.title}</Text>
              <Pressable accessibilityRole="button" accessibilityLabel={t('Space actions')} onPress={() => setMenu(selected)}
                style={({ pressed }) => ({ width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center', backgroundColor: pressed || menu ? '#ededed' : 'transparent' })}>
                <Ellipsis size={23} color={ink} strokeWidth={1.7} />
              </Pressable>
            </View>
            <Hint error>{t(error)}</Hint>
          </View>
          {!selected.published ? (
            <Hint>{t('This space is waiting for its first publication.')}</Hint>
          ) : active ? (
            <CachedDocument id={selected.id} />
          ) : (
            <Hint>{t('Loading…')}</Hint>
          )}
        </>
      ) : selectedId ? (
        <View style={{ flex: 1, paddingTop: inset.top + 12, paddingHorizontal: 20, gap: 18 }}>
          {sidebar && <View style={{ width: 44, height: 44 }} />}
          <Hint error={!!error}>{t(error || 'Loading…')}</Hint>
        </View>
      ) : (
        <ScrollView contentContainerStyle={{ paddingBottom: bottomInset }}>
          {header}
          {navigation}
          <View style={{ padding: 20, gap: 14 }}>
            <Text style={{ color: ink, fontSize: 22, fontWeight: '600' }}>{t('Spaces')}</Text>
            <Hint>{t('Ask Kami to build a space for you, then return here to use it.')}</Hint>
            <Button label={t('Reload')} onPress={() => setVersion((v) => v + 1)} />
            <Hint error>{t(error)}</Hint>
            {!rows.length && <Hint>{t('No spaces yet.')}</Hint>}
            {rows
              .filter((r) => !cache.isDeleted(r.id))
              .map((row) => (
                <Pressable key={row.id} accessibilityRole="button" accessibilityLabel={row.title} onLongPress={() => setMenu(row)} onPress={() => { setSelected(row); void cache.refresh(row.id).catch(() => {}) }}>
                  <Panel>
                    <Text style={{ color: ink, fontSize: 18 }}>
                      {row.pinned ? '★ ' : ''}
                      {row.title}
                    </Text>
                    <Hint>{t(row.published ? 'Published' : 'Draft')}</Hint>
                  </Panel>
                </Pressable>
              ))}
          </View>
        </ScrollView>
      )}
      {menu && <SpaceActionsSheet space={menu} onClose={() => setMenu(undefined)} onUpdated={() => setVersion(v => v + 1)} />}
    </View>
  )
}

function CachedDocument({ id }: { id: string }) {
  const cache = useSpaceCache()
  const entry = useCachedSpace(id), { t } = useLocale()
  const request = useMemo(() => cache.pageRequest(id), [cache, id, entry.generation])
  return entry.view?.html ? <SpaceDocument key={id + ':' + entry.generation} id={id} html={entry.view.html} request={request} /> : <View><Hint error={entry.error}>{t(entry.error ? 'Could not open space.' : 'Loading…')}</Hint>{entry.error && <Button label={t('Retry')} onPress={() => void cache.refresh(id).catch(() => {})} />}</View>
}
