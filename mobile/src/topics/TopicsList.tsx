import { useEffect, useState, type ReactNode } from 'react'
import { Pressable, StyleSheet, Text, View, type LayoutChangeEvent } from 'react-native'
import { ChevronDown, ChevronRight, Hash, Plus } from 'lucide-react-native'
import type { Topic } from '../../../frontend/src/tasks/duties'
import { useTopics } from '../../../frontend/src/topics/useTopics'
import type { SessionRow } from '../api'
import { useLocale } from '../locale'
import { ChatRow, rowStyles, type Asking } from './ChatRow'

/** The topics, each with the chats about one thing within it. Every row stands directly in the list, which scrolls to the open one. */
export function TopicsList({ selected, open: openChat, asks, disabled, chatRow, placed, onChoose, onMenu, onNewTopic, onNewChat, onBringBack }: {
  /** The highlighted chat, and the one that is open under the list. */
  selected?: string; open?: string; asks: (chat: string) => Asking; disabled: boolean
  chatRow: (row: SessionRow, inside?: boolean) => ReactNode; placed: (chat: string) => (event: LayoutChangeEvent) => void
  onChoose: (chat: string) => void; onMenu: (topic: Topic) => void; onNewTopic: () => void; onNewChat: (topic: string) => void; onBringBack: (topic: Topic) => void
}) {
  const { t } = useLocale(), topics = useTopics()
  const [open, setOpen] = useState<string[]>([]), [old, setOld] = useState(false)
  const archived = topics.topics.filter(topic => topic.archived), current = openChat && topics.topicOf(openChat)
  // Going to a topic, or to a chat in it, shows the chats inside. It can be folded again while it is open.
  useEffect(() => { if (current) setOpen(slugs => slugs.includes(current) ? slugs : [...slugs, current]) }, [current, openChat])
  return <>
    <View style={listStyles.head}>
      <Text accessibilityRole="header" style={listStyles.caption}>{t('Topics')}</Text>
      <Pressable accessibilityRole="button" accessibilityLabel={t('New topic')} onPress={onNewTopic} hitSlop={8} style={({ pressed }) => [listStyles.add, pressed && rowStyles.pressed]}><Plus size={19} color="#4b4b4b" strokeWidth={1.7} /></Pressable>
    </View>
    {topics.active().flatMap(topic => {
      const unfolded = open.includes(topic.slug), chats = topics.inside(topic.slug), Fold = unfolded ? ChevronDown : ChevronRight
      // A folded topic also speaks for the chats that cannot be seen.
      const asking = asks(topic.sessionId) ?? (unfolded ? undefined : chats.map(row => asks(row.sessionId)).find(Boolean))
      const unread = topics.unread(topic.sessionId) + (unfolded ? 0 : chats.reduce((sum, row) => sum + topics.unread(row.sessionId), 0))
      return [
        <ChatRow key={topic.slug} title={topic.title} icon={Hash} selected={topic.sessionId === selected} asking={asking} unread={unread} disabled={disabled} onLayout={placed(topic.sessionId)}
          menu={{ label: t('Topic actions'), open: () => onMenu(topic) }} onPress={() => onChoose(topic.sessionId)}
          before={<Pressable accessibilityRole="button" accessibilityLabel={t('Chats in {name}', { name: topic.title })} accessibilityState={{ expanded: unfolded }}
            onPress={() => setOpen(slugs => unfolded ? slugs.filter(slug => slug !== topic.slug) : [...slugs, topic.slug])} style={listStyles.fold}><Fold size={16} color="#777" /></Pressable>} />,
        ...unfolded ? chats.map(row => chatRow(row, true)) : [],
        ...unfolded ? [<Pressable key={topic.slug + ':new'} accessibilityRole="button" accessibilityLabel={t('New chat in {name}', { name: topic.title })} disabled={disabled} onPress={() => onNewChat(topic.slug)}
          style={({ pressed }) => [listStyles.newChat, pressed && rowStyles.pressed]}><Plus size={17} color="#777" /><Text style={listStyles.newLabel}>{t('New chat')}</Text></Pressable>] : [],
      ]
    })}
    {archived.length > 0 && <Pressable accessibilityRole="button" accessibilityState={{ expanded: old }} onPress={() => setOld(!old)} style={listStyles.archived}>
      {old ? <ChevronDown size={16} color="#777" /> : <ChevronRight size={16} color="#777" />}<Text style={rowStyles.note}>{t('Archived topics')} ({archived.length})</Text></Pressable>}
    {old && archived.map(topic => <View key={topic.slug} style={listStyles.back}>
      <Text numberOfLines={1} style={[rowStyles.label, { flex: 1, fontSize: 16, color: '#777' }]}>{topic.title}</Text>
      <Pressable accessibilityRole="button" accessibilityLabel={t('Bring back {name}', { name: topic.title })} onPress={() => onBringBack(topic)} style={listStyles.bring}><Text style={listStyles.bringLabel}>{t('Bring back')}</Text></Pressable>
    </View>)}
  </>
}

export const listStyles = StyleSheet.create({
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: 28, marginTop: 14, marginBottom: 2 },
  caption: { fontSize: 12, lineHeight: 16, fontWeight: '500', color: '#8a8a8a', textTransform: 'uppercase' },
  add: { width: 28, height: 28, alignItems: 'center', justifyContent: 'center', borderRadius: 14 },
  fold: { width: 36, height: 44, alignItems: 'center', justifyContent: 'center' },
  newChat: { minHeight: 44, marginLeft: 23, marginRight: -9, paddingHorizontal: 14, flexDirection: 'row', alignItems: 'center', gap: 14, borderRadius: 23 },
  newLabel: { color: '#777', fontSize: 15 },
  archived: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 8, marginLeft: 1 },
  back: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 8, paddingLeft: 25 },
  bring: { minHeight: 44, justifyContent: 'center', paddingHorizontal: 6 }, bringLabel: { color: '#181818', fontSize: 14, textDecorationLine: 'underline' },
})
