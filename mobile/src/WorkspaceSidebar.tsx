import { useEffect, useRef, useState, useSyncExternalStore, type ComponentRef } from 'react'
import { Alert, Pressable, ScrollView, StyleSheet, Text, View, type LayoutChangeEvent } from 'react-native'
import { MessageCircle, Plus, Settings2 } from 'lucide-react-native'
import { ApiError, type Controller, problem, type SessionRow } from './api'
import type { WaitingList } from '../../frontend/src/agents/waiting'
import type { TranscriptCache } from '../../frontend/src/chat/transcriptCache'
import type { Topic } from '../../frontend/src/tasks/duties'
import { useTopics } from '../../frontend/src/topics/useTopics'
import { Button, Hint } from './ui'
import { useChief } from './Bit'
import { useLocale } from './locale'
import { ChatRow } from './topics/ChatRow'
import { ChatSheet, MoveSheet, NameSheet, TopicActionsSheet, type Doing } from './topics/Sheets'
import { listStyles, TopicsList } from './topics/TopicsList'

type Props = {
  waiting: WaitingList
  api: Controller; cache: TranscriptCache; active: boolean; selectedChat?: string;
  topInset: number; bottomInset: number
  close: (action?: () => void) => void
  onSettings: () => void; onChat: (id: string) => void; onModelSettings: () => void
}
// A long list grows as it is scrolled.
const batch = 30

export function WorkspaceSidebar({ waiting, api, cache, active, selectedChat, topInset, bottomInset, close, onChat, onModelSettings, onSettings }: Props) {
  const topics = useTopics()
  const { t, language } = useLocale()
  const { called } = useChief()
  useSyncExternalStore(waiting.subscribe, waiting.get)
  const asks = (id: string) => waiting.asks(id) ?? cache.summary(id)?.pending
  const [creating, setCreating] = useState(false), [error, setError] = useState('')
  const [doing, setDoing] = useState<Doing>(), [limit, setLimit] = useState(batch)
  const [choice, setChoice] = useState<string>()
  const shown = useRef(active), busy = useRef(false), scroll = useRef<ComponentRef<typeof ScrollView>>(null)
  shown.current = active
  const highlighted = choice ?? selectedChat
  const side = topics.side().filter(row => row.sessionId !== api.mainSessionId)
  const visibleSide = side.slice(0, Math.max(limit, side.findIndex(row => row.sessionId === selectedChat) + 1))
  const [, invalidate] = useState(0)
  useEffect(() => { if (active) setChoice(undefined) }, [active, selectedChat])
  useEffect(() => active ? cache.subscribe('@summaries', () => invalidate(v => v + 1)) : undefined, [active, cache])
  // The open chat is in view each time the list opens.
  const rowTops = useRef(new Map<string, number>())
  const placed = (id: string) => (event: LayoutChangeEvent) => { rowTops.current.set(id, event.nativeEvent.layout.y) }
  useEffect(() => {
    if (!active || !selectedChat) return
    const frame = requestAnimationFrame(() => { const top = rowTops.current.get(selectedChat); if (top !== undefined) scroll.current?.scrollTo({ y: Math.max(0, top - 88), animated: false }) })
    return () => cancelAnimationFrame(frame)
  }, [active])

  function choose(id: string) { setChoice(id); close(() => onChat(id)) }
  function more() { if (visibleSide.length < side.length) setLimit(visibleSide.length + batch); else topics.more() }
  async function createChat(topic?: string) {
    if (busy.current) return
    busy.current = true; setCreating(true); setError('')
    try {
      const { sessionId } = await api.createSession(topic)
      topics.added({ sessionId, createdAt: new Date().toISOString(), topic })
      topics.refresh()
      if (shown.current) close(() => onChat(sessionId))
    } catch (error) {
      setError(problem(error, '无法创建会话，请重试。'))
      if (shown.current && error instanceof ApiError && error.code === 'model_default_required') close(onModelSettings)
    } finally { busy.current = false; setCreating(false) }
  }
  async function archive(row: SessionRow, stop = false) {
    setError('')
    try {
      await api.archive(row.sessionId, stop); topics.removed(row.sessionId); cache.delete(row.sessionId)
      if (selectedChat === row.sessionId) close(() => onChat(api.mainSessionId))
    } catch (error) {
      if (!stop && error instanceof ApiError && ['session_has_schedule', 'session_busy'].includes(error.code)) {
        Alert.alert(t('停止并归档会话？'), t('将停止正在运行的会话和关联的启用中任务。会话记录和文件会保留。'), [
          { text: t('返回'), style: 'cancel' }, { text: t('停止并归档'), style: 'destructive', onPress: () => void archive(row, true) },
        ])
      } else setError(problem(error, '无法归档会话。'))
    }
  }
  const askArchive = (row: SessionRow) => Alert.alert(t('归档此会话？'), t('会话将从列表隐藏。'), [
    { text: t('返回'), style: 'cancel' }, { text: t('归档'), style: 'destructive', onPress: () => void archive(row) },
  ])
  async function attempt(action: () => Promise<unknown>, failed: string) {
    setError('')
    try { await action() } catch { setError(failed) }
  }
  /** Its chats leave the list with it, so the open one makes way for the main chat. */
  async function archiveTopic(topic: Topic) {
    const leaves = selectedChat && topics.topicOf(selectedChat) === topic.slug
    await topics.archive(topic.slug, true)
    if (leaves) close(() => onChat(api.mainSessionId))
  }
  const rowTitle = (row: SessionRow) => row.title || t('New chat')
  // A chat cannot be moved into the topic where it already is.
  const others = (row: SessionRow) => topics.active().filter(topic => topic.slug !== row.topic)
  const chatRow = (row: SessionRow, inside?: boolean) => <ChatRow key={row.sessionId} title={rowTitle(row)} icon={MessageCircle} inside={inside} disabled={creating} onLayout={placed(row.sessionId)}
    note={row.title ? undefined : new Date(row.createdAt).toLocaleString(language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}
    selected={highlighted === row.sessionId} asking={asks(row.sessionId)} unread={topics.unread(row.sessionId)}
    menu={{ label: t('Chat actions'), open: () => setDoing({ kind: 'chat', row }) }} onPress={() => choose(row.sessionId)} />
  const done = () => setDoing(undefined)
  return <>
    <View testID="workspace-sidebar-sections" style={[styles.content, { paddingTop: topInset + 14, paddingBottom: bottomInset + 18 }]}>
      <View style={styles.accountRow}>
        <Text accessibilityRole="header" numberOfLines={1} style={styles.account}>{api.profile.account}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('设置')} onPress={() => close(onSettings)} style={({ pressed }) => [styles.corner, pressed && styles.pressed]}><Settings2 size={22} color="#343434" strokeWidth={1.7} /></Pressable>
      </View>
      <Hint error>{t(error || (topics.failed ? 'Could not load chats.' : ''))}</Hint>
      {topics.failed && <Button label={t('Retry')} onPress={topics.refresh} />}
      <ScrollView ref={scroll} testID="workspace-chats-scroll" style={styles.scroll} contentContainerStyle={{ paddingHorizontal: 9, paddingBottom: 12 }} bounces={false} nestedScrollEnabled
        showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled scrollEventThrottle={120}
        onScroll={({ nativeEvent: { layoutMeasurement, contentOffset, contentSize } }) => { if (contentSize.height - layoutMeasurement.height - contentOffset.y < 200) more() }}>
        <ChatRow title={called} icon={MessageCircle} selected={highlighted === api.mainSessionId} asking={asks(api.mainSessionId)} unread={topics.unread(api.mainSessionId)} disabled={creating}
          onLayout={placed(api.mainSessionId)} onPress={() => choose(api.mainSessionId)} />
        {!topics.loaded && !topics.failed && <Text style={styles.empty}>{t('Loading…')}</Text>}
        {topics.loaded && <TopicsList selected={highlighted} open={selectedChat} asks={asks} disabled={creating} chatRow={chatRow} placed={placed} onChoose={choose}
          onMenu={topic => setDoing({ kind: 'topic', topic })} onNewTopic={() => setDoing({ kind: 'new-topic' })} onNewChat={topic => void createChat(topic)}
          onBringBack={topic => void attempt(() => topics.archive(topic.slug, false), 'Could not save the topic. Try again.')} />}
        <View style={listStyles.head}>
          <Text accessibilityRole="header" style={listStyles.caption}>{t('Side chats')}</Text>
          <Pressable accessibilityRole="button" accessibilityLabel={t('新会话')} disabled={creating} onPress={() => void createChat()} hitSlop={8} style={({ pressed }) => [listStyles.add, pressed && styles.pressed]}><Plus size={19} color="#4b4b4b" strokeWidth={1.7} /></Pressable>
        </View>
        {topics.loaded && visibleSide.map(row => chatRow(row))}
        {topics.loaded && !side.length && !topics.hasMore && <Text style={styles.empty}>{t('No side chats yet')}</Text>}
        {(visibleSide.length < side.length || topics.hasMore) && <Pressable accessibilityRole="button" onPress={more} style={styles.more}><Text style={styles.note}>{t('Load more')}</Text></Pressable>}
      </ScrollView>
    </View>
    {doing?.kind === 'chat' && <ChatSheet title={rowTitle(doing.row)} row={doing.row} movable={others(doing.row).length > 0} next={setDoing} close={done} archive={() => askArchive(doing.row)}
      moveOut={() => void attempt(() => topics.move(doing.row.sessionId, ''), 'Could not move the chat. Try again.')} />}
    {doing?.kind === 'topic' && <TopicActionsSheet topic={doing.topic} next={setDoing} close={done} archive={() => void attempt(() => archiveTopic(doing.topic), 'Could not save the topic. Try again.')} />}
    {doing?.kind === 'rename' && <NameSheet title="Rename chat" label="Chat title" initial={doing.row.title} problem="Could not rename chat. Try again." close={done}
      save={async title => { topics.titled(doing.row.sessionId, (await api.rename(doing.row.sessionId, title)).title) }} />}
    {doing?.kind === 'move' && <MoveSheet topics={others(doing.row)} move={slug => topics.move(doing.row.sessionId, slug)} close={done} />}
    {doing?.kind === 'make-topic' && <NameSheet title="Make this a topic" label="Topic name" initial={doing.row.title} problem="Could not save the topic. Try again." close={done}
      save={async title => { await topics.create(title, doing.row.sessionId) }} />}
    {doing?.kind === 'rename-topic' && <NameSheet title="Rename topic" label="Topic name" initial={doing.topic.title} problem="Could not save the topic. Try again." close={done}
      save={async title => { await topics.rename(doing.topic.slug, title) }} />}
    {doing?.kind === 'new-topic' && <NameSheet title="New topic" label="Topic name" problem="Could not save the topic. Try again." close={done}
      save={async title => { const { sessionId } = await topics.create(title); return () => choose(sessionId) }} />}
  </>
}
const styles = StyleSheet.create({
  scroll: { flex: 1, minHeight:0, marginHorizontal:-9 },
  content: { flex:1, paddingHorizontal: 18, minHeight:0 }, accountRow: { flexDirection: 'row', alignItems: 'center', marginBottom: 10, marginRight: -10 }, corner: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center' }, account: { flex: 1, fontSize: 24, lineHeight: 31, fontWeight: '600', color: '#171717', letterSpacing: -.5 },
  pressed: { backgroundColor: '#e6e6e6', transform: [{ scale: .988 }] },
  more: { minHeight: 40, justifyContent: 'center' }, note: { fontSize: 12, color: '#777' }, empty: { color: '#888', fontSize: 14, lineHeight: 22, paddingVertical: 10 },
})
