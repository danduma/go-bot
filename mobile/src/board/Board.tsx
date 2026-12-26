import { useState, type ReactNode } from 'react'
import { ActivityIndicator, Keyboard, Linking, Platform, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native'
import { CalendarDays, Check, EllipsisVertical, Hash, MessageCircle, Plus, RefreshCw, Sparkles, ThumbsDown, ThumbsUp, X } from 'lucide-react-native'
import { goalMessage, ideaSections, postMessage, validDue, type BoardPage, type Goal, type GoalInput, type Post } from '../../../frontend/src/board/board'
import { DateTimePickerAndroid } from '@react-native-community/datetimepicker'
import { byTopic } from '../../../frontend/src/topics/filter'
import { useTopics } from '../../../frontend/src/topics/useTopics'
import { Bell } from '../agents/Bell'
import { TopicChips } from '../AppTopic'
import { TopicFilter } from '../topics/TopicFilter'
import type { Controller } from '../api'
import { MarkdownText } from '../MarkdownText'
import { useLocale } from '../locale'
import { Button, edge, Field, Hint, IconButton, ink, muted, s, Sheet, SheetScroll, success } from '../ui'
import { useBoard, type BoardState } from './useBoard'

type Props = {
  api: Controller; page: BoardPage; active: boolean; topInset: number; bottomInset: number
  /** With `topic` it is asked in the chat of that topic. */
  ask: (text: string, send?: boolean, topic?: string) => void
  /** The topic whose goals are shown. */
  topic?: string; onTopic: (slug?: string) => void
  onTasks: () => void
}

/** The buttons beside the menu, and the name of the page under them. */
function PageTop({ title, topInset, children }: { title: string; topInset: number; children?: ReactNode }) {
  const { t } = useLocale()
  return <View style={[styles.top, { paddingTop: topInset + 10 }]}>
    <View style={styles.actions}>{children}<Bell /></View>
    <Text accessibilityRole="header" style={styles.title}>{t(title)}</Text>
  </View>
}
/** The top of Plans, whose two halves are what the owner wants and what runs on a schedule. */
export function PlansTop({ value, topInset, onChange }: { value: 'goals' | 'tasks'; topInset: number; onChange: () => void }) {
  const { t } = useLocale()
  return <View style={styles.plans}><PageTop title="Plans" topInset={topInset} />
    <View accessibilityRole="tablist" style={styles.halves}>{([['goals', 'Goals'], ['tasks', 'Scheduled tasks']] as const).map(([id, label]) => <Pressable key={id} accessibilityRole="tab" accessibilityState={{ selected: id === value }}
      onPress={() => { if (id !== value) onChange() }} style={[styles.half, id === value && styles.halfOn]}><Text numberOfLines={1} style={[s.caption, id === value && { color: ink, fontWeight: '600' }]}>{t(label)}</Text></Pressable>)}</View>
  </View>
}

export function BoardScreen({ api, page, active, topInset, bottomInset, ask, topic, onTopic, onTasks }: Props) {
  const { t } = useLocale()
  const state = useBoard(api, active)
  const { board, error, off } = state
  const [pulling, setPulling] = useState(false)
  const today = page !== 'goals'
  const refresher = <RefreshControl refreshing={pulling} progressViewOffset={topInset + 60} onRefresh={() => { setPulling(true); void state.load().finally(() => setPulling(false)) }} />
  const top = <>
      {today ? <PageTop title="Today" topInset={topInset}>{!off && board && (board.running
        ? <View style={s.row}><ActivityIndicator size="small" color={muted} /><Text style={s.meta}>{t('Updating…')}</Text></View>
        : <IconButton label={t('Update now')} onPress={() => void state.refresh()}><RefreshCw size={19} color={muted} /></IconButton>)}</PageTop>
        : <PlansTop value="goals" topInset={topInset} onChange={onTasks} />}
      <Hint error>{t(error)}</Hint>
      {today && off && <View style={styles.notice}><Text style={s.body}>{t('Kami writes this page while proactive assistance is on.')}</Text>
        <Button primary label={t('Turn on')} onPress={() => void state.turnOn()} /></View>}
  </>
  return <View style={{ flex: 1, backgroundColor: '#fff' }}>
    <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={[styles.page, { paddingBottom: bottomInset + 20 }]} refreshControl={refresher}>
      {top}
      {!board ? !error && <ActivityIndicator color={muted} /> : today ? <><Ideas state={state} ask={ask} /><Feed state={state} ask={ask} /></>
        : <Goals state={state} ask={ask} topic={topic} onTopic={onTopic} />}
    </ScrollView>
  </View>
}

function Empty({ children }: { children: string }) {
  return <Text style={styles.empty}>{children}</Text>
}
function Line() { return <View style={styles.line} /> }

function Feed({ state: { board, calls, change, load, refresh }, ask }: { state: BoardState; ask: Props['ask'] }) {
  const { t, language } = useLocale()
  const [brief, setBrief] = useState<string>()
  const rate = (post: Post, feedback: 'up' | 'down') => {
    const next = post.feedback === feedback ? '' : feedback
    void change(old => ({ ...old, feed: old.feed.map(row => row.id === post.id ? { ...row, feedback: next || undefined } : row) }), () => calls.rate(post.id, next))
  }
  return <>
    <Text accessibilityRole="header" style={styles.section}>{t('Feed')}</Text>
    <Pressable accessibilityRole="button" onPress={() => setBrief(board!.feedBrief)} style={({ pressed }) => [styles.brief, pressed && s.pressed]}>
      <Sparkles size={18} color={muted} /><Text numberOfLines={2} style={[s.body, { flex: 1 }, !board!.feedBrief && { color: muted }]}>{board!.feedBrief || t('What do you want in your feed?')}</Text>
    </Pressable>
    {!board!.feed.length && <Empty>{t('Nothing here yet. Kami adds posts each morning.')}</Empty>}
    {board!.feed.map((post, index) => <View key={post.id} style={{ gap: 10 }}>
      {index > 0 && <Line />}
      <Text style={s.meta}>{[post.emoji, post.topic, new Date(post.createdAt).toLocaleDateString(language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })].filter(Boolean).join('  ')}</Text>
      <Text style={styles.itemTitle}>{post.title}</Text>
      <MarkdownText text={post.body} />
      {!!post.sources?.length && <View style={styles.sources}>{post.sources.map(source => <Pressable key={source.url} accessibilityRole="link" onPress={() => void Linking.openURL(source.url)} style={styles.source}>
        <Text numberOfLines={1} style={styles.sourceLabel}>{source.title || source.url}</Text></Pressable>)}</View>}
      <View style={[s.row, { gap: 4, marginLeft: -12 }]}>
        <IconButton label={t('More like this')} accessibilityState={{ selected: post.feedback === 'up' }} onPress={() => rate(post, 'up')}><ThumbsUp size={19} color={post.feedback === 'up' ? ink : muted} fill={post.feedback === 'up' ? ink : 'none'} /></IconButton>
        <IconButton label={t('Less like this')} accessibilityState={{ selected: post.feedback === 'down' }} onPress={() => rate(post, 'down')}><ThumbsDown size={19} color={post.feedback === 'down' ? ink : muted} fill={post.feedback === 'down' ? ink : 'none'} /></IconButton>
        <Pressable accessibilityRole="button" onPress={() => ask(postMessage(post))} style={styles.discuss}><MessageCircle size={19} color={muted} /><Text style={s.caption}>{t('Discuss')}</Text></Pressable>
        <View style={{ flex: 1 }} />
        <IconButton label={t('Remove')} onPress={() => void change(old => ({ ...old, feed: old.feed.filter(row => row.id !== post.id) }), () => calls.remove('feed', post.id))}><X size={18} color={muted} /></IconButton>
      </View>
    </View>)}
    {brief !== undefined && <Sheet title={t('Feed')} onClose={() => setBrief(undefined)}>{afterClose => <SheetScroll>
      <Field label={t('What do you want in your feed?')} multiline autoFocus value={brief} onChangeText={setBrief} maxLength={2000} />
      <Button primary label={t('Save')} onPress={() => afterClose(() => { void change(old => ({ ...old, feedBrief: brief.trim() }), () => calls.configure({ feedBrief: brief })).then(saved => { if (saved) void refresh(); else void load() }) })} />
    </SheetScroll>}</Sheet>}
  </>
}

function Ideas({ state: { board, calls, change }, ask }: { state: BoardState; ask: Props['ask'] }) {
  const { t } = useLocale(), [all, setAll] = useState(false)
  const ideas = ideaSections(board!.ideas).flatMap(section => section.items)
  return <View style={{ gap: 16 }}>
    <Text accessibilityRole="header" style={styles.section}>{t('Ideas')}</Text>
    {!ideas.length && <Empty>{t('No ideas yet. Kami suggests things based on your chats and goals.')}</Empty>}
    {(all ? ideas : ideas.slice(0, 3)).map((idea, index) => <View key={idea.id} style={{ gap: 16 }}>
      {index > 0 && <Line />}
      <View style={{ flexDirection: 'row', gap: 14 }}>
        <Pressable accessibilityRole="button" accessibilityHint={t('Do it')} onPress={() => ask(idea.prompt, true)} style={({ pressed }) => [{ flex: 1, flexDirection: 'row', gap: 14 }, pressed && s.pressed]}>
          <Text style={styles.emoji}>{idea.emoji || '💡'}</Text>
          <View style={{ flex: 1, gap: 4 }}><Text style={styles.itemTitle}>{idea.title}</Text><Text style={styles.detail}>{idea.detail}</Text></View>
        </Pressable>
        <IconButton label={t('Not interested') + ': ' + idea.title} onPress={() => void change(old => ({ ...old, ideas: old.ideas.filter(row => row.id !== idea.id) }), () => calls.remove('ideas', idea.id))}><X size={18} color={muted} /></IconButton>
      </View>
    </View>)}
    {ideas.length > 3 && <Pressable accessibilityRole="button" onPress={() => setAll(!all)} style={styles.more}><Text style={s.caption}>{t(all ? 'Show less' : 'Show more')}</Text></Pressable>}
  </View>
}

function Goals({ state: { board, calls, change, load }, ask, topic, onTopic }: { state: BoardState } & Pick<Props, 'ask' | 'topic' | 'onTopic'>) {
  const { t, language } = useLocale(), topics = useTopics()
  const [all, setAll] = useState(false), [completed, setCompleted] = useState(false)
  const [editing, setEditing] = useState<Goal | { topic?: string }>(), [menu, setMenu] = useState<Goal>()
  const goals = byTopic(board!.goals, topic), open = goals.filter(goal => !goal.done), done = goals.filter(goal => goal.done)
  const toggle = (goal: Goal) => void change(old => ({ ...old, goals: old.goals.map(row => row.id === goal.id ? { ...row, done: !goal.done } : row) }), () => calls.updateGoal(goal.id, { done: !goal.done }))
  const date = (due: string) => new Date(due + 'T12:00:00').toLocaleDateString(language, { day: 'numeric', month: 'short' })
  const row = (goal: Goal) => <View key={goal.id} style={styles.goal}>
    <Pressable accessibilityRole="checkbox" accessibilityLabel={goal.title} accessibilityState={{ checked: goal.done }} hitSlop={10} onPress={() => toggle(goal)} style={[styles.box, goal.done && styles.boxDone]}>{goal.done && <Check size={16} color="#fff" strokeWidth={3} />}</Pressable>
    <Pressable accessibilityRole="button" accessibilityHint={t('Work on this in chat')} onPress={() => ask(goalMessage(goal), true, goal.topic)} style={({ pressed }) => [{ flex: 1, gap: 3 }, pressed && s.pressed]}>
      <Text style={[styles.itemTitle, goal.done && { color: muted, textDecorationLine: 'line-through' }]}>{goal.title}</Text>
      {!!(goal.progress || goal.detail) && <Text numberOfLines={goal.done ? 1 : 3} style={styles.detail}>{goal.progress || goal.detail}</Text>}
      {!!goal.topic && <View style={[s.row, { gap: 5 }]}><Hash size={13} color={muted} /><Text numberOfLines={1} style={[s.meta, { flexShrink: 1 }]}>{topics.title(goal.topic)}</Text></View>}
      {!!goal.due && !goal.done && <View style={[s.row, { gap: 5 }]}><CalendarDays size={14} color={muted} /><Text style={s.meta}>{t('Due {date}', { date: date(goal.due) })}</Text></View>}
    </Pressable>
    <IconButton label={t('Edit goal') + ': ' + goal.title} onPress={() => setMenu(goal)}><EllipsisVertical size={19} color={muted} /></IconButton>
  </View>
  return <>
    <TopicFilter topic={topic} onTopic={onTopic} />
    <View style={[s.row, { minHeight: 44 }]}><View style={styles.tracking}><View style={styles.dot} /></View><Text style={[styles.itemTitle, { flex: 1, color: success }]}>{t('Tracking')}</Text>
      <IconButton label={t('Create a goal')} onPress={() => setEditing({ topic })}><Plus size={22} color={muted} /></IconButton></View>
    {!open.length && <Empty>{topic ? t('No goals in this topic yet.') : t('No goals yet. Create one or ask for it in chat.')}</Empty>}
    {(all ? open : open.slice(0, 5)).map(row)}
    {open.length > 5 && <Pressable accessibilityRole="button" onPress={() => setAll(!all)} style={styles.more}><Text style={s.caption}>{t(all ? 'Show less' : 'Show more')}</Text></Pressable>}
    {!!done.length && <><Line /><Pressable accessibilityRole="button" accessibilityState={{ expanded: completed }} onPress={() => setCompleted(!completed)} style={styles.more}><Text style={s.caption}>{t('Completed')} ({done.length})</Text></Pressable>{completed && done.map(row)}</>}
    {menu && <Sheet title={menu.title} onClose={() => setMenu(undefined)}>{afterClose => <SheetScroll>
      <Button primary label={t('Work on this in chat')} onPress={() => afterClose(() => ask(goalMessage(menu), true, menu.topic))} />
      <Button label={t('Edit goal')} onPress={() => afterClose(() => setEditing(menu))} />
      <Button label={t(menu.done ? 'Track again' : 'Mark as done')} onPress={() => afterClose(() => toggle(menu))} />
      <Button dangerTone label={t('Remove')} onPress={() => afterClose(() => void change(old => ({ ...old, goals: old.goals.filter(row => row.id !== menu.id) }), () => calls.remove('goals', menu.id)))} />
    </SheetScroll>}</Sheet>}
    {editing && <GoalSheet goal={editing} close={() => setEditing(undefined)} save={async input => {
      await ('id' in editing ? calls.updateGoal(editing.id, input) : calls.createGoal(input)); await load()
    }} />}
  </>
}

function DueDate({ value, change }: { value: string; change: (value: string) => void }) {
  const { t, language } = useLocale()
  if (Platform.OS !== 'android') return <Field label={t('Due date (YYYY-MM-DD)')} keyboardType="numbers-and-punctuation" value={value} onChangeText={change} maxLength={10} />
  const date = value ? new Date(value + 'T12:00:00') : undefined
  const two = (part: number) => String(part).padStart(2, '0')
  return <View style={[s.row, { minHeight: 48 }]}>
    <Pressable accessibilityRole="button" onPress={() => { Keyboard.dismiss(); DateTimePickerAndroid.open({ value: date ?? new Date(), mode: 'date', onChange: (event, next) => {
      if (event.type === 'set' && next) change(next.getFullYear() + '-' + two(next.getMonth() + 1) + '-' + two(next.getDate()))
    } }) }} style={({ pressed }) => [s.field, s.row, { flex: 1 }, pressed && s.pressed]}>
      <CalendarDays size={18} color={muted} /><Text style={date ? s.body : [s.body, { color: muted }]}>{date ? t('Due {date}', { date: date.toLocaleDateString(language, { day: 'numeric', month: 'long', year: 'numeric' }) }) : t('Due {date}', { date: '…' })}</Text>
    </Pressable>
    {!!date && <IconButton label={t('Remove')} onPress={() => change('')}><X size={18} color={muted} /></IconButton>}
  </View>
}

function GoalSheet({ goal, close, save }: { goal: Goal | { topic?: string }; close: () => void; save: (input: GoalInput) => Promise<void> }) {
  const { t } = useLocale(), topics = useTopics()
  const existing = 'id' in goal ? goal : undefined
  const [title, setTitle] = useState(existing?.title ?? ''), [detail, setDetail] = useState(existing?.detail ?? ''), [due, setDue] = useState(existing?.due ?? '')
  const [topic, setTopic] = useState(goal.topic ?? '')
  const places = [{ slug: '', title: t('No topic') }, ...topics.active()]
  if (!places.some(item => item.slug === topic)) places.push({ slug: topic, title: topics.title(topic) })
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  return <Sheet title={t(existing ? 'Edit goal' : 'Create a goal')} onClose={close}>{afterClose => <SheetScroll>
    <Field label={t('What do you want to achieve?')} autoCapitalize="sentences" autoFocus={!existing} value={title} onChangeText={setTitle} maxLength={120} />
    <Field label={t('Details')} autoCapitalize="sentences" multiline value={detail} onChangeText={setDetail} maxLength={2000} />
    <DueDate value={due} change={setDue} />
    {places.length > 1 && <View style={{ gap: 6 }}><Text style={s.caption}>{t('Topic')}</Text><TopicChips label={t('Topic')} items={places} chosen={topic} disabled={busy} onChoose={setTopic} /></View>}
    <Hint error>{t(error)}</Hint>
    <Button primary label={t('Save')} busy={busy} disabled={!title.trim() || !validDue(due.trim())} onPress={() => {
      setBusy(true); setError('')
      save({ title: title.trim(), detail: detail.trim(), due: due.trim(), category: existing?.category ?? 'other', ...(topic !== (existing?.topic ?? '') && { topic }) }).then(() => afterClose(() => {}), () => { setBusy(false); setError('Could not save. Try again.') })
    }} />
  </SheetScroll>}</Sheet>
}

const styles = StyleSheet.create({
  page: { paddingHorizontal: 20, gap: 16, width: '100%', maxWidth: 620, alignSelf: 'center', flexGrow: 1 },
  // The menu button of the workspace stands at the left of the actions.
  top: { gap: 8 }, actions: { flexDirection: 'row', alignItems: 'center', justifyContent: 'flex-end', minHeight: 44 },
  plans: { gap: 14 }, halves: { flexDirection: 'row', padding: 3, borderRadius: 24, backgroundColor: '#f3f4f5' },
  half: { flex: 1, minHeight: 40, alignItems: 'center', justifyContent: 'center', paddingHorizontal: 8, borderRadius: 21 }, halfOn: { backgroundColor: '#fff', boxShadow: '0 2px 9px rgba(23,25,28,0.07)' },
  title: { color: ink, fontSize: 28, lineHeight: 36, fontWeight: '600', letterSpacing: -.5 },
  section: { color: ink, fontSize: 20, lineHeight: 28, fontWeight: '600', marginTop: 6 },
  itemTitle: { color: ink, fontSize: 17, lineHeight: 23, fontWeight: '600' },
  detail: { color: muted, fontSize: 15, lineHeight: 22 },
  empty: { color: muted, fontSize: 15, lineHeight: 22, paddingVertical: 12 },
  notice: { gap: 12, padding: 16, borderRadius: 20, backgroundColor: '#f1f2f3' },
  line: { height: StyleSheet.hairlineWidth, backgroundColor: edge, marginHorizontal: -20 },
  brief: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 52, paddingHorizontal: 16, paddingVertical: 10, borderRadius: 26, backgroundColor: '#f1f2f3' },
  sources: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  source: { maxWidth: '100%', minHeight: 36, justifyContent: 'center', borderRadius: 18, paddingHorizontal: 13, backgroundColor: '#f1f2f3' },
  sourceLabel: { color: ink, fontSize: 13, fontWeight: '500' },
  discuss: { flexDirection: 'row', alignItems: 'center', gap: 7, minHeight: 44, paddingHorizontal: 10 },
  emoji: { width: 38, fontSize: 28, lineHeight: 36, textAlign: 'center' },
  goal: { flexDirection: 'row', alignItems: 'flex-start', gap: 14, paddingVertical: 4 },
  box: { width: 25, height: 25, borderRadius: 7, borderWidth: 2, borderColor: muted, alignItems: 'center', justifyContent: 'center' },
  boxDone: { backgroundColor: success, borderColor: success },
  tracking: { width: 25, height: 25, borderRadius: 13, alignItems: 'center', justifyContent: 'center', backgroundColor: '#dff2e7' },
  dot: { width: 8, height: 8, borderRadius: 4, backgroundColor: success },
  more: { minHeight: 44, justifyContent: 'center' },
})
