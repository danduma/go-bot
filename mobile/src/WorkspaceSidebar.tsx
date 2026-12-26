import { useEffect, useRef, useState, useSyncExternalStore, type ComponentRef } from 'react'
import { Alert, Animated, Easing, Pressable, ScrollView, StyleSheet, Text, useWindowDimensions, View } from 'react-native'
import { ChevronDown, ChevronRight, MessageCircle, Plus, Store, Images, Settings2 } from 'lucide-react-native'
import { ApiError, type Controller, problem, type SessionRow } from './api'
import type { WaitingList } from '../../frontend/src/agents/waiting'
import type { TranscriptCache } from '../../frontend/src/chat/transcriptCache'
import type { AppRow } from '../../frontend/src/apps/bridge'
import { appIcon } from './appIcons'
import { Button, Field, Hint, Sheet, SheetScroll, useReducedMotion } from './ui'
import { AppActionsSheet } from './AppActionsSheet'
import { useAppCache, useApps } from '../../frontend/src/apps/cacheContext'
import { useChief } from './Bit'
import { useLocale } from './locale'

type Props = {
  waiting: WaitingList
  api: Controller; cache: TranscriptCache; active: boolean; selectedChat?: string; selectedApp?: string; selectedMarket: boolean;
  topInset: number; bottomInset: number
  close: (action?: () => void) => void
  onLibrary: () => void; onSettings: () => void
  onChat: (id: string) => void; onApp: (id: string) => void; onModelSettings: () => void; onMarket: () => void
}
export function WorkspaceSidebar({ waiting, api, cache, active, selectedChat, selectedApp, selectedMarket, topInset, bottomInset, close, onChat, onApp, onModelSettings, onMarket, onLibrary, onSettings }: Props) {
  const appCache = useAppCache(), list = useApps(), apps = list.rows ?? []
  const [appActions, setAppActions] = useState<AppRow>(), [appsOpen, setAppsOpen] = useState(false)
  const { t } = useLocale(), { height } = useWindowDimensions()
  const { called } = useChief()
  useSyncExternalStore(waiting.subscribe, waiting.get)
  const asks = (id: string) => waiting.asks(id) ?? cache.summary(id)?.pending
  const [rows, setRows] = useState<SessionRow[]>([])
  const [cursor, setCursor] = useState(''), [loading, setLoading] = useState(false), [creating, setCreating] = useState(false)
  const [error, setError] = useState('')
  const [rename, setRename] = useState<SessionRow>(), [title, setTitle] = useState(''), [renaming, setRenaming] = useState(false)
  const [choice, setChoice] = useState<string>()
  const epoch = useRef(0), busy = useRef(false), chatScroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const reduced = useReducedMotion(), selection = useRef(new Animated.Value(0)).current
  const chats = [{ sessionId: api.mainSessionId, title: called, createdAt: '', isMain: true }, ...rows.filter(row => row.sessionId !== api.mainSessionId && !row.app)]
  const selectedIndex = chats.findIndex(row => (choice ?? (!selectedApp && !selectedMarket ? selectedChat : undefined)) === row.sessionId)
  const selectionRevealed = useRef(false)
  const highlightedApp = choice ? (choice.startsWith('app:') ? choice.slice(6) : undefined) : selectedApp
  const highlightedMarket = choice ? choice === 'market' : selectedMarket
  const listHeight = Math.min(4 * 44, Math.max(44, (height - topInset - bottomInset - 220) / 3))
  useEffect(() => {
    if (!active) { selectionRevealed.current = false; return }
    if (selectedIndex < 0 || selectionRevealed.current) return
    selectionRevealed.current = true
    requestAnimationFrame(() => chatScroll.current?.scrollTo({ y: Math.max(0, selectedIndex * 44 - 88), animated: false }))
  }, [active, selectedIndex])
  const [, invalidate] = useState(0)
  useEffect(() => { if (active) setChoice(undefined) }, [active, selectedChat, selectedApp, selectedMarket])
  useEffect(() => {
    if (selectedIndex < 0) return
    const animation = Animated.timing(selection, { toValue: selectedIndex * 44, duration: reduced ? 0 : 170, easing: Easing.out(Easing.cubic), useNativeDriver: true })
    animation.start(); return () => animation.stop()
  }, [selectedIndex, selection, reduced])
  async function loadChats(next = '') {
    const current = epoch.current
    setLoading(true)
    try {
      const result = await api.sessions(next)
      if (current !== epoch.current) return
      setRows(old => next ? [...old, ...result.sessions.filter(row => !old.some(item => item.sessionId === row.sessionId))] : result.sessions)
      setCursor(result.nextCursor ?? ''); setError('')
    } catch (error) { if (current === epoch.current) setError(problem(error, '无法读取会话。')) }
    finally { if (current === epoch.current) setLoading(false) }
  }
  useEffect(() => {
    if (!active) return
    void loadChats()
    const unsubscribe = cache.subscribe('@sessions', () => void loadChats())
    const summaries = cache.subscribe('@summaries', () => invalidate(v => v + 1))
    return () => { epoch.current++; unsubscribe(); summaries() }
  }, [active, api, cache])
  async function createChat() {
    if (busy.current) return
    busy.current = true; setCreating(true)
    const current = epoch.current
    try {
      const result = await api.createSession()
      if (current === epoch.current) close(() => onChat(result.sessionId))
    } catch (error) {
      if (current === epoch.current) {
        setError(problem(error, '无法创建会话，请重试。'))
        if (error instanceof ApiError && error.code === 'model_default_required') close(onModelSettings)
      }
    } finally { busy.current = false; setCreating(false) }
  }
  async function archive(row: SessionRow, stop = false) {
    try {
      await api.archive(row.sessionId, stop); cache.delete(row.sessionId)
      if (selectedChat === row.sessionId) close(() => onChat(api.mainSessionId))
      else void loadChats()
    } catch (error) {
      if (!stop && error instanceof ApiError && ['session_has_schedule', 'session_busy'].includes(error.code)) {
        Alert.alert(t('停止并归档会话？'), t('将停止正在运行的会话和关联的启用中任务。会话记录和文件会保留。'), [
          { text: t('返回'), style: 'cancel' }, { text: t('停止并归档'), style: 'destructive', onPress: () => void archive(row, true) },
        ])
      } else setError(problem(error, '无法归档会话。'))
    }
  }
  function actions(row: SessionRow) {
    if (row.isMain) return
    Alert.alert(row.title || t('未命名会话'), undefined, [
      { text: t('返回'), style: 'cancel' },
      { text: t('重命名会话'), onPress: () => { setTitle(row.title || ''); setRename(row); setError('') } },
      { text: t('归档'), style: 'destructive', onPress: () => Alert.alert(t('归档此会话？'), t('会话将从列表隐藏。'), [
        { text: t('返回'), style: 'cancel' }, { text: t('归档'), style: 'destructive', onPress: () => void archive(row) },
      ]) },
    ])
  }
  async function saveTitle() {
    if (!rename || !title.trim() || renaming) return
    setRenaming(true)
    try { await api.rename(rename.sessionId, title); setRename(undefined); void loadChats() }
    catch { setError('无法重命名会话，请重试。') }
    finally { setRenaming(false) }
  }
  return <>
    <View testID="workspace-sidebar-sections" style={[styles.content, {paddingTop:topInset+14}]}>
      <View style={styles.accountRow}>
        <Text accessibilityRole="header" numberOfLines={1} style={styles.account}>{api.profile.account}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('Library')} onPress={() => close(onLibrary)} style={({ pressed }) => [styles.corner, pressed && styles.pressed]}><Images size={22} color="#343434" strokeWidth={1.7} /></Pressable>
        <Pressable accessibilityRole="button" accessibilityLabel={t('设置')} onPress={() => close(onSettings)} style={({ pressed }) => [styles.corner, pressed && styles.pressed]}><Settings2 size={22} color="#343434" strokeWidth={1.7} /></Pressable>
      </View>
      <View style={styles.sectionHead}>
        <Text style={styles.caption}>{t('会话')}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('新会话')} disabled={creating} onPress={() => void createChat()} hitSlop={8} style={({ pressed }) => [styles.add, pressed && styles.pressed]}><Plus size={19} color="#4b4b4b" strokeWidth={1.7} /></Pressable>
      </View>
      <ScrollView ref={chatScroll} testID="workspace-chats-scroll" style={{ marginHorizontal: -9, height: Math.min(chats.length * 44 + (cursor ? 40 : 0), listHeight), flexGrow:0, flexShrink:0 }} contentContainerStyle={{ paddingHorizontal: 9 }} bounces={false} nestedScrollEnabled
        showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled>
        <View>
          {selectedIndex >= 0 && <Animated.View pointerEvents="none" style={[styles.selection, { transform: [{ translateY: selection }] }]} />}
          {chats.map(row => <Pressable key={row.sessionId} accessibilityRole="button" accessibilityLabel={row.isMain ? called : row.title || t('未命名会话')}
            accessibilityState={{ selected: row.sessionId === selectedChat && !highlightedApp && !highlightedMarket }} disabled={creating}
            onPress={() => { setChoice(row.sessionId); close(() => onChat(row.sessionId)) }} onLongPress={() => actions(row)}
            style={({ pressed }) => [styles.row, pressed && styles.pressed]}>
            <MessageCircle size={24} color="#202020" strokeWidth={1.7} />
            <Text numberOfLines={1} style={styles.label}>{row.isMain ? called : row.title || t('未命名会话')}</Text>
            {!!asks(row.sessionId) && <View accessibilityLabel={t(asks(row.sessionId) === 'approval' ? 'Approval needed' : 'Answer needed')} style={styles.attention} />}
          </Pressable>)}
          {!!cursor && <Pressable accessibilityRole="button" disabled={loading} onPress={() => void loadChats(cursor)} style={styles.more}><Text style={styles.note}>{t(loading ? '正在读取会话…' : '查看更早的会话')}</Text></Pressable>}
        </View>
      </ScrollView>
      {!!error && <Hint error>{t(error)}</Hint>}
      <View style={styles.divider} />
      <Pressable testID="workspace-apps-toggle" accessibilityRole="button" accessibilityLabel={t('Apps')} accessibilityState={{ expanded: appsOpen }} onPress={() => setAppsOpen(!appsOpen)} style={({ pressed }) => [styles.appsToggle, pressed && styles.pressed]}>
        {appsOpen ? <ChevronDown size={16} color="#777" /> : <ChevronRight size={16} color="#777" />}
        <Text style={[styles.caption, { flex: 1 }]}>{t('Apps')}</Text>{apps.length > 0 && <Text style={styles.note}>{apps.length}</Text>}
      </Pressable>
      {!appsOpen ? <View style={styles.scroll} /> : <ScrollView testID="workspace-apps-scroll" style={styles.scroll} contentContainerStyle={{paddingHorizontal:9}} bounces={false} showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled>
      {apps.map(row => {
        const Icon = appIcon(row.type)
        return <Pressable key={row.id} accessibilityRole="button" accessibilityLabel={row.title} accessibilityState={{ selected: row.id === selectedApp }}
          onLongPress={() => setAppActions(row)} onPress={() => { setChoice('app:' + row.id); close(() => onApp(row.id)) }} style={({ pressed }) => [styles.row, row.id === highlightedApp && styles.appSelected, pressed && styles.pressed]}>
          <Icon size={25} color="#494949" strokeWidth={1.65} /><Text numberOfLines={1} style={styles.label}>{row.title}</Text>{!!row.tile && <Text numberOfLines={1} style={[styles.note, { maxWidth: '40%' }]}>{row.tile}</Text>}{!!row.chat && !!asks(row.chat) && <View accessibilityLabel={t(asks(row.chat) === 'approval' ? 'Approval needed' : 'Answer needed')} style={styles.attention} />}
        </Pressable>
      })}
      {!apps.length && !list.error && <Text style={styles.empty}>{t(!list.rows ? 'Loading…' : 'No apps yet.')}</Text>}
      {list.error && <Pressable accessibilityRole="button" onPress={() => void appCache.apps(true).catch(() => {})} style={styles.more}><Text style={styles.note}>{t('无法读取应用，点击重试')}</Text></Pressable>}
      </ScrollView>}
    </View>
    <View style={[styles.marketSection, { paddingBottom: bottomInset + 18 }]}>
      <Pressable testID="workspace-app-market-button" accessibilityRole="button" accessibilityLabel={t('App market')} accessibilityState={{ selected: highlightedMarket }}
        onPress={() => { setChoice('market'); close(onMarket) }} style={({ pressed }) => [styles.marketButton, highlightedMarket && styles.marketSelected, pressed && styles.pressed]}>
        <Store size={22} color="#343434" strokeWidth={1.7} />
        <Text style={styles.marketLabel}>{t('App market')}</Text>
        <ChevronRight size={17} color="#919191" strokeWidth={1.7} />
      </Pressable>
    </View>
    {appActions && <AppActionsSheet app={appActions} leave={close} onClose={() => setAppActions(undefined)} />}
    {rename && <Sheet title={t('重命名会话')} onClose={() => setRename(undefined)} beforeDismiss={dismiss => { if (!renaming) dismiss() }}>{() => <SheetScroll>
      <Field label={t('会话标题')} value={title} onChangeText={setTitle} maxLength={160} autoFocus editable={!renaming} onSubmitEditing={() => void saveTitle()} />
      <Hint error>{t(error)}</Hint><Button label={t('保存')} primary busy={renaming} disabled={!title.trim()} onPress={() => void saveTitle()} />
    </SheetScroll>}</Sheet>}
  </>
}
const styles = StyleSheet.create({
  scroll: { flex: 1, minHeight:0, marginHorizontal:-9 },
  marketSection: { paddingHorizontal: 18, paddingTop: 14, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: '#e7e7e7' },
  marketButton: { minHeight: 52, flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 15, borderRadius: 17, borderWidth: 1, borderColor: '#e8e8eb', backgroundColor: '#f5f5f6' },
  marketSelected: { backgroundColor: '#e9e9ed', borderColor: '#dcdce1' },
  marketLabel: { flex: 1, color: '#222', fontSize: 16, lineHeight: 23, fontWeight: '500', letterSpacing: -.2 },
  content: { flex:1, paddingHorizontal: 18, minHeight:0 }, accountRow: { flexDirection: 'row', alignItems: 'center', marginBottom: 10, marginRight: -10 }, corner: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center' }, account: { flex: 1, fontSize: 24, lineHeight: 31, fontWeight: '600', color: '#171717', letterSpacing: -.5 },
  sectionHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', height: 20, marginBottom: 4 },
  caption: { fontSize: 12, lineHeight: 16, fontWeight: '500', color: '#a3a3a3', textTransform: 'uppercase' }, add: { width: 28, height: 26, alignItems: 'center', justifyContent: 'center', borderRadius: 14 },
  row: { height: 44, flexDirection: 'row', alignItems: 'center', gap: 14, paddingHorizontal: 14, borderRadius: 23, marginHorizontal: -9 },
  label: { flex: 1, color: '#181818', fontSize: 18, lineHeight: 24, letterSpacing: -.3, fontWeight: '400' },
  selection: { position: 'absolute', left: -9, right: -9, top: 0, height: 44, borderRadius: 23, backgroundColor: '#f0f0f2' },
  pressed: { backgroundColor: '#e6e6e6', transform: [{ scale: .988 }] }, appSelected: { backgroundColor: '#f0f0f2' },
  divider: { height: StyleSheet.hairlineWidth, backgroundColor: '#e7e7e7', marginTop: 8, marginBottom: 2 }, appsToggle: { flexDirection: 'row', alignItems: 'center', gap: 6, minHeight: 44, marginHorizontal: -9, paddingHorizontal: 9, borderRadius: 14 },
  attention: { width: 5, height: 5, borderRadius: 3, backgroundColor: '#bd8738' }, more: { minHeight: 40, justifyContent: 'center' }, note: { fontSize: 12, color: '#777' }, empty: { color: '#888', fontSize: 14, lineHeight: 22, paddingTop: 12 },
})
