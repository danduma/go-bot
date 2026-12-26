import { useEffect, useRef, useState } from 'react'
import { Alert, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native'
import { CalendarDays, ChartNoAxesColumnIncreasing, ChevronRight, Clock3, FileText, FolderOpen, Hash, Inbox, ListChecks, MessageSquare, Plus, Send, type LucideIcon } from 'lucide-react-native'
import { ApiError, Controller, problem, type Schedule, type ScheduleState } from './api'
import { useLocale, type Language } from './locale'
import { intervalLabel } from '../../frontend/src/i18n/format'
import type { TranscriptCache } from '../../frontend/src/chat/transcriptCache'
import { dutyProblem, taskPlace, unscheduledDuties, type Duty, type PlacedDuty, type Topic } from '../../frontend/src/tasks/duties'
import { byTopic } from '../../frontend/src/topics/filter'
import { TopicFilter } from './topics/TopicFilter'
import { ScheduleEditor, WeekdayLabels, scheduleError, targetLabels, timingLabels } from './ScheduleEditor'
import { accent, Button, Hint, IconButton, ink, muted, Panel, s, success, Sheet, SheetScroll, TintIcon, type PageChrome } from './ui'

const labels = { active: '启用中', paused: '已暂停', ended: '已结束' }
const colors = { active: '#f0f1f2', paused: '#f0f1f2', ended: '#edf3ef' }
const detailSurfaceColors = ['#f4f4f5', '#f4f4f5', '#f4f4f5'] as const
const time = (language: Language, value?: string) => {
  const date = value ? new Date(value) : null
  return date && Number.isFinite(date.getTime()) && date.getFullYear() > 1
    ? date.toLocaleString(language, { year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : '—'
}

function ruleSummary(task: Schedule, language: Language, t: (label: string) => string) {
  const { record } = task
  if (record.kind === 'at' || record.kind === 'after' || (record.kind === 'rrule' && /[;:]COUNT=1(?:;|$)/.test(record.rrule ?? ''))) return t('仅一次')
  if (record.kind === 'every') {
    const seconds = record.everySeconds ?? 0
    const unit = seconds % 3600 === 0 ? ['小时', 3600] as const : seconds % 60 === 0 ? ['分钟', 60] as const : ['秒', 1] as const
    return intervalLabel(t, language, seconds / unit[1], unit[0] === '小时' ? 'hour' : unit[0] === '分钟' ? 'minute' : 'second')
  }
  if (record.kind === 'daily' || record.kind === 'weekly') {
    const days = record.weekdays?.map(day => WeekdayLabels(language)[day - 1]).join(' · ')
    return [t(timingLabels[record.kind]), days, record.time?.slice(0, 5)].filter(Boolean).join(' · ')
  }
  const frequency = record.rrule?.match(/FREQ=(MINUTELY|HOURLY|DAILY|WEEKLY|MONTHLY|YEARLY)/)?.[1]
  const frequencies: Record<string, string> = { MINUTELY: '按分钟重复', HOURLY: '按小时重复', DAILY: '按日重复', WEEKLY: '按周重复', MONTHLY: '按月重复', YEARLY: '按年重复' }
  return frequency ? t(frequencies[frequency]) : t('自定义规则')
}

const taskTabs = [{ id: 'upcoming', label: '待执行' }, { id: 'completed', label: '已完成' }] as const
type TaskTab = typeof taskTabs[number]['id']
type Screen = { mode: 'create' } | { mode: 'detail'; id: string } | { mode: 'duty'; path: string } | { mode: 'edit'; task: Schedule }

function groupTasks(tasks: Schedule[], tab: TaskTab, clock: number, language: Language) {
  const dateKey = (date: Date) => [date.getFullYear(), date.getMonth(), date.getDate()].join('/')
  const today = new Date(clock)
  const groups = new Map<string, { title: string; items: Schedule[] }>()
  for (const task of tasks) {
    const date = new Date(tab === 'completed' ? task.lastDelivery?.deliveredAt ?? task.record.scheduledAt : task.record.scheduledAt)
    const key = task.status !== 'paused' && date.getFullYear() > 1 ? dateKey(date) : 'undated'
    if (!groups.has(key)) {
      const title = key === 'undated' ? '' : date.toLocaleDateString(language, { month: 'short', day: 'numeric', year: date.getFullYear() === today.getFullYear() ? undefined : 'numeric' })
      groups.set(key, { title, items: [] })
    }
    groups.get(key)!.items.push(task)
  }
  return Array.from(groups, ([key, group]) => ({ key, ...group }))
}

function taskIcon(kind: Schedule['record']['kind']) {
  switch (kind) {
    case 'every': return { Icon: ChartNoAxesColumnIncreasing, background: '#f1f2f3', color: '#666a70' }
    case 'daily': case 'weekly': case 'cron': return { Icon: CalendarDays, background: '#f1f2f3', color: '#666a70' }
    default: return { Icon: FileText, background: '#f1f2f3', color: '#666a70' }
  }
}

export function Tasks({ api, cache, active, openChat, topic: wanted, onTopic, header, navigation, bottomInset = 0 }: PageChrome & { api: Controller; cache: TranscriptCache; active: boolean; openChat: (id: string) => void; topic?: string; onTopic: (slug?: string) => void }) {
  const { t, language } = useLocale()

  const [allTasks, setTasks] = useState<Schedule[]>([])
  const tasks = byTopic(allTasks, wanted)
  const [topics, setTopics] = useState<Topic[]>([])
  const [tab, setTab] = useState<TaskTab>('upcoming')
  const [screen, setScreen] = useState<Screen>()
  const [refreshing, setRefreshing] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [actionError, setActionError] = useState('')
  const [feedback, setFeedback] = useState('')
  const [busy, setBusy] = useState(false)
  const requestID = useRef(0)
  const [clock, setClock] = useState(Date.now())

  async function refresh(fromPull = false) {
    const request = ++requestID.current
    if (fromPull) setRefreshing(true)
    const [page, places] = await Promise.allSettled([api.schedules(), api.topics()])
    if (request !== requestID.current) return
    // One list is still of use when the other cannot be read.
    if (page.status === 'fulfilled') { setTasks(page.value.tasks); setLoaded(true) }
    if (places.status === 'fulfilled') setTopics(places.value.topics)
    setError(page.status === 'rejected' ? problem(page.reason, '无法读取任务，请下拉重试。')
      : places.status === 'rejected' ? problem(places.reason, 'Could not load duties. Try again.') : '')
    setRefreshing(false)
  }

  useEffect(() => {
    if (!active) return
    let coalesce: ReturnType<typeof setTimeout> | undefined
    const changed = () => {
      clearTimeout(coalesce)
      coalesce = setTimeout(() => void refresh(), 100)
    }
    const unsubscribe = ['@schedule', '@topics'].map(name => cache.subscribe(name, changed))
    void refresh()
    const timer = setInterval(() => setClock(Date.now()), 1000)
    return () => {
      ++requestID.current
      unsubscribe.forEach(stop => stop())
      clearInterval(timer)
      clearTimeout(coalesce)
    }
  }, [api, active, cache])

  const selected = screen?.mode === 'detail' ? screen.id : ''
  const task = allTasks.find(item => item.record.id === selected)
  const shown = tasks.filter(item => (item.status === 'ended') === (tab === 'completed'))
    .sort((a, b) => tab === 'completed'
      ? (b.lastDelivery?.deliveredAt ?? b.record.scheduledAt).localeCompare(a.lastDelivery?.deliveredAt ?? a.record.scheduledAt)
      : Number(a.status === 'paused') - Number(b.status === 'paused') || a.record.scheduledAt.localeCompare(b.record.scheduledAt))
  const allDuties = unscheduledDuties(topics, allTasks).filter(row => !wanted || row.topic.slug === wanted), duties = tab === 'upcoming' ? allDuties : []
  const groups = groupTasks(shown, tab, clock, language)

  function show(value?: Screen) {
    setActionError('')
    setFeedback('')
    setScreen(value)
  }

  async function mutate(action: () => Promise<unknown>, message = '', close = false, explain: (cause: unknown) => string = scheduleError) {
    setBusy(true)
    setActionError('')
    setFeedback('')
    try {
      await action()
      if (close) setScreen(undefined)
      await refresh()
      setFeedback(message)
    } catch (cause) {
      setActionError(explain(cause))
      await refresh()
    } finally {
      setBusy(false)
    }
  }

  return <>
    <ScrollView stickyHeaderIndices={navigation ? [1] : undefined} contentContainerStyle={{ paddingBottom: bottomInset + 24 }} refreshControl={<RefreshControl refreshing={refreshing} onRefresh={() => void refresh(true)} />}>
      <View style={styles.top}>{header}</View>
      {navigation && <View style={{ backgroundColor: '#fff' }}>{navigation}</View>}
      <View style={styles.page}>
      <View>
      <View style={styles.heading}>
        <Text accessibilityRole="header" style={styles.sectionTitle}>{t('Scheduled tasks')}</Text>
        <IconButton label={t('新建任务')} style={styles.add} disabled={busy} onPress={() => show({ mode: 'create' })}>
          <Plus size={22} color={ink} strokeWidth={1.75} />
        </IconButton>
      </View>
      <View accessibilityRole="tablist" style={styles.tabs}>{taskTabs.map(({ id, label }) =>
        <Pressable key={id} accessibilityRole="tab" accessibilityState={{ selected: id === tab }}
          onPress={() => setTab(id)} style={[styles.tab, id === tab && styles.selectedTab]}>
          <Text style={[styles.tabLabel, id === tab && styles.selectedLabel]}>{t(label)}</Text>
        </Pressable>)}</View>
      </View>
      <TopicFilter topic={wanted} onTopic={onTopic} />
      <Hint error>{t(error || (!screen ? actionError : ''))}</Hint>
      {!screen && <Hint>{t(feedback)}</Hint>}
      {!shown.length && !duties.length && loaded && !error && <Panel style={styles.empty}>
        <CalendarDays color={accent} size={27} />
        <Text style={s.body}>{t(tab === 'completed' ? '暂无已完成任务' : '暂无待执行任务')}</Text>
        {!tasks.length && !allDuties.length && tab === 'upcoming' && <Hint>{wanted ? t('Nothing is planned in this topic.') : t('在会话中让助手安排任务后，任务会出现在这里。')}</Hint>}
      </Panel>}
      {groups.map(group => <View key={group.key} style={styles.group}>
        {!!group.title && <Text accessibilityRole="header" style={styles.groupTitle}>{group.title}</Text>}
        {group.items.map(item => <TaskRow key={item.record.id} task={item} topic={taskPlace(item, topics).title} onPress={() => show({ mode: 'detail', id: item.record.id })} />)}
      </View>)}
      {duties.length > 0 && <View style={styles.group}>
        {duties.map(row => <DutyRow key={row.duty.path} {...row} onPress={() => show({ mode: 'duty', path: row.duty.path })} />)}
      </View>}
      {tab === 'completed' && shown.length > 0 &&
        <Button label={t('清理已结束任务')} dangerTone disabled={busy} onPress={() => Alert.alert(t('清理已结束任务？'), t('将删除任务和投递历史。会话记录会保留。'), [
          { text: t('取消'), style: 'cancel' },
          { text: t('删除'), style: 'destructive', onPress: () => void mutate(() => api.deleteEndedSchedules()) },
        ])} />}
      </View>
    </ScrollView>
    {active && screen && <Sheet title={t(screen.mode === 'create' ? '新建任务' : screen.mode === 'edit' ? '编辑任务' : '任务详情')}
      hideTitle={screen.mode === 'detail' && !!task || screen.mode === 'duty'} surfaceColors={screen.mode === 'detail' || screen.mode === 'duty' ? detailSurfaceColors : undefined}
      onClose={() => show()}>{afterClose => {
        const open = (id: string) => afterClose(() => { show(); openChat(id) })
        if (screen.mode === 'create' || screen.mode === 'edit') {
          const original = screen.mode === 'edit' ? screen.task : undefined
          const returnTo = () => show(original ? { mode: 'detail', id: original.record.id } : undefined)
          return <ScheduleEditor key={original?.record.id ?? 'create'} api={api} task={original}
            onSaved={() => { returnTo(); void refresh() }} onCancel={returnTo} />
        }
        if (screen.mode === 'duty') {
          const row = allDuties.find(row => row.duty.path === screen.path)
          if (!row) return <SheetScroll><Hint>{t('This duty was removed.')}</Hint></SheetScroll>
          const { topic, duty } = row
          return <SheetScroll>
            <View style={styles.detailHeading}>
              <View style={[styles.detailGlyph, { backgroundColor: '#f1f2f3' }]}><ListChecks size={28} color="#666a70" strokeWidth={1.75} /></View>
              <View style={styles.detailTitleWrap}>
                <Text accessibilityRole="header" style={styles.detailTitle}>{duty.title}</Text>
                <TaskBadge status={duty.paused ? 'paused' : 'active'} />
              </View>
            </View>
            <DetailCard icon={duty.when === 'news' ? Inbox : Clock3} label={t('执行时间')} value={duty.when === 'news' ? t('When something new comes in') : duty.schedule || '—'} note={duty.instructions} />
            <DetailCard icon={Hash} label={t('Topic')} value={topic.title} />
            <DutyNews duty={duty} />
            <Hint error>{t(actionError)}</Hint>
            <Button label={t('打开会话')} onPress={() => open(topic.sessionId)} />
            <View style={styles.wrap}>
              <Button label={t(duty.paused ? 'Resume duty' : 'Pause duty')} disabled={busy} onPress={() => void mutate(() => api.pauseDuty(duty, !duty.paused), '', false, dutyError)} />
              <Button label={t('Remove duty')} dangerTone disabled={busy} onPress={() => Alert.alert(t('Remove this duty?'), t('Its instructions will be deleted. The conversation stays.'), [
                { text: t('取消'), style: 'cancel' },
                { text: t('移除'), style: 'destructive', onPress: () => void mutate(() => api.removeDuty(duty), '', true, dutyError) },
              ])} />
            </View>
          </SheetScroll>
        }
        if (!task) return <SheetScroll><Hint>{t('此任务已删除。')}</Hint></SheetScroll>
        const id = task.record.id
        const linked = task.target?.kind === 'session' ? task.target.sessionId : task.lastDelivery?.targetSessionId
        const held = !!task.executionActive
        const limited = !!task.deliveryFloorEndsAt && Date.parse(task.deliveryFloorEndsAt) > clock
        const target = task.target ? t(targetLabels[task.target.kind]) : t('已有会话')
        const needsSession = !linked && !!task.target && task.target.kind !== 'session'
        const place = taskPlace(task, topics)
        const { Icon, background, color } = taskIcon(task.record.kind)
        return <SheetScroll>
          <View style={styles.detailHeading}>
            <View style={[styles.detailGlyph, { backgroundColor: background }]}><Icon size={28} color={color} strokeWidth={1.75} /></View>
            <View style={styles.detailTitleWrap}>
              <Text accessibilityRole="header" style={styles.detailTitle}>{task.record.title}</Text>
              <TaskBadge status={task.status} />
            </View>
          </View>
          <DetailCard icon={Clock3} label={t(task.status === 'active' ? '下次运行' : '触发规则')}
            value={task.status === 'active' ? time(language, task.record.scheduledAt) : ruleSummary(task, language, t)}
            note={[task.status === 'active' && ruleSummary(task, language, t), task.record.timeZone].filter(Boolean).join(' · ')} />
          {place.title ? <DetailCard icon={Hash} label={t('Topic')} value={place.title} note={task.record.prompt} />
            : <DetailCard icon={MessageSquare} label={t('投递目标')} value={target + (needsSession ? ' · ' + t('首次投递时创建') : '')} note={task.record.prompt} />}
          {!!task.target?.create?.cwd && <DetailCard icon={FolderOpen} label={t('工作目录')} value={task.target.create.cwd} />}
          <DetailCard icon={Send} label={t('上次投递')} value={task.lastDelivery ? time(language, task.lastDelivery.deliveredAt) : '—'} />
          <DutyNews duty={place.duty} />
          {place.resting && <Hint>{t('This topic is archived. Its duties rest until you bring it back.')}</Hint>}
          {held && <Hint>{t('上一条投递仍在排队或执行。')}</Hint>}
          {limited && <Hint>{t('下次可立即运行') + ' · ' + time(language, task.deliveryFloorEndsAt)}</Hint>}
          <Hint error>{t(actionError)}</Hint>
          <Hint>{t(feedback)}</Hint>
          {!place.resting && <Button label={t('立即运行')} primary disabled={held || limited || busy} onPress={() => void mutate(() => api.runSchedule(id), '指令已投递到会话。')} />}
          {linked && !place.resting && <Button label={t('打开会话')} onPress={() => open(linked)} />}
          <View style={styles.wrap}>
            {task.status !== 'ended' && !place.resting && <Button label={t(task.status === 'active' ? '暂停任务' : '恢复任务')} disabled={busy}
              onPress={() => void mutate(() => api.editSchedule(id, task.updatedAt ?? null, { active: task.status !== 'active' }))} />}
            {!place.resting && <Button label={t('编辑任务')} disabled={busy} onPress={() => show({ mode: 'edit', task })} />}
            <Button label={t('删除任务')} dangerTone disabled={busy} onPress={() => Alert.alert(t('删除任务？'), t('将删除任务和投递历史。会话记录会保留。'), [
              { text: t('取消'), style: 'cancel' },
              { text: t('删除'), style: 'destructive', onPress: () => void mutate(() => api.deleteSchedule(id, task.updatedAt ?? null), '', true) },
            ])} />
          </View>
        </SheetScroll>
      }}</Sheet>}
    </>
}

function DetailCard({ icon: Icon, label, value, note }: { icon: LucideIcon; label: string; value: string; note?: string }) {
  return <Panel style={styles.detailCard}>
    <Icon size={19} color={muted} strokeWidth={1.65} style={styles.detailCardIcon} />
    <View style={styles.detailCardCopy}>
      <Text style={styles.rowCaption}>{label}</Text>
      <Text style={styles.detailValue}>{value}</Text>
      {!!note && <Text style={s.meta}>{note}</Text>}
    </View>
  </Panel>
}

const dutyError = (cause: unknown) => dutyProblem(cause instanceof ApiError ? cause.code : undefined)

/** Why a duty does not run, and what came of it the last time. */
function DutyNews({ duty }: { duty?: Duty }) {
  const { t, language } = useLocale()
  const last = duty?.lastResult
  return <>
    {!!duty?.problem && <Hint error>{t('This duty cannot run.') + ' ' + t(duty.problem)}</Hint>}
    {last && <DetailCard icon={FileText} label={t('Last result')} value={t(last.outcome === 'failed' ? 'Failed' : 'Completed') + ' · ' + time(language, last.at)}
      note={[last.error, last.text].filter(Boolean).join('\n\n')} />}
  </>
}

function DutyRow({ topic, duty, onPress }: PlacedDuty & { onPress: () => void }) {
  const { t } = useLocale()
  return <Pressable accessibilityRole="button" onPress={onPress} style={({ pressed }) => [styles.row, pressed && s.pressed]}>
    <TintIcon background="#f1f2f3"><ListChecks size={21} color="#666a70" strokeWidth={1.75} /></TintIcon>
    <View style={styles.rowCopy}>
      <Text style={styles.taskTitle} numberOfLines={2}>{duty.title}</Text>
      <Text style={styles.rowCaption} numberOfLines={2}>{topic.title + ' · ' + t(duty.problem ? 'This duty cannot run.' : 'When something new comes in')}</Text>
    </View>
    <TaskBadge status={duty.paused ? 'paused' : 'active'} list />
    <ChevronRight color={muted} size={16} />
  </Pressable>
}

function TaskRow({ task, topic, onPress }: { task: Schedule; topic?: string; onPress: () => void }) {
  const { language, t } = useLocale()
  const { Icon, background, color } = taskIcon(task.record.kind)
  const hour = (value: string) => {
    const date = new Date(value)
    return date.getFullYear() > 1 ? date.toLocaleTimeString(language, { hour: 'numeric', minute: '2-digit' }) : '—'
  }
  let caption = ruleSummary(task, language, t)
  if (task.status === 'active') caption = task.executionActive ? t('排队或执行中') : t('下次运行') + ' · ' + hour(task.record.scheduledAt)
  if (task.status === 'ended' && task.lastDelivery) caption = t('上次投递') + ' · ' + hour(task.lastDelivery.deliveredAt)
  return <Pressable accessibilityRole="button" onPress={onPress} style={({ pressed }) => [styles.row, pressed && s.pressed]}>
    <TintIcon background={background}><Icon size={21} color={color} strokeWidth={1.75} /></TintIcon>
    <View style={styles.rowCopy}>
      <Text style={styles.taskTitle} numberOfLines={2}>{task.record.title}</Text>
      <Text style={styles.rowCaption} numberOfLines={2}>{[topic, caption].filter(Boolean).join(' · ')}</Text>
    </View>
    <TaskBadge status={task.status} list />
    <ChevronRight color={muted} size={16} />
  </Pressable>
}

function TaskBadge({ status, list }: { status: ScheduleState; list?: boolean }) {
  const { t } = useLocale()
  return <Text style={[styles.badge, list && styles.listBadge, { backgroundColor: colors[status], color: status === 'ended' ? success : muted }]}>{t(list && status === 'ended' ? '已完成' : labels[status])}</Text>
}

const styles = StyleSheet.create({
  top: { paddingHorizontal: 20, maxWidth: 620, width: '100%', alignSelf: 'center' },
  page: { paddingHorizontal: 20, paddingTop: 14, paddingBottom: 8, gap: 14, maxWidth: 620, width: '100%', alignSelf: 'center' },
  heading: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  sectionTitle: { fontSize: 18, fontWeight: '500', color: ink, letterSpacing: -.3 },
  add: { borderRadius: 22 },
  tabs: { flexDirection: 'row', gap: 26, borderBottomWidth: StyleSheet.hairlineWidth, borderColor: '#eceef0' },
  tab: { minHeight: 42, alignItems: 'center', justifyContent: 'center', paddingHorizontal: 2, borderBottomWidth: 2, borderColor: 'transparent' },
  selectedTab: { borderBottomColor: ink },
  tabLabel: { color: muted, fontSize: 15, fontWeight: '500', textAlign: 'center' },
  selectedLabel: { color: ink, fontWeight: '600' },
  group: { gap: 10 },
  groupTitle: { fontSize: 13, fontWeight: '500', letterSpacing: 0, color: ink, marginHorizontal: 3, marginBottom: 1 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 12, paddingVertical: 13, minHeight: 70, borderRadius: 15,
    backgroundColor: '#f6f6f7', borderWidth: StyleSheet.hairlineWidth, borderColor: '#f0f1f2' },
  rowCopy: { flex: 1, gap: 3 },
  rowCaption: { color: muted, fontSize: 14, lineHeight: 20 },
  wrap: { flexDirection: 'row', flexWrap: 'wrap', gap: 7 },
  empty: { alignItems: 'center', paddingVertical: 27 },
  taskTitle: { fontSize: 16, fontWeight: '500', color: ink },
  badge: { alignSelf: 'flex-start', color: accent, fontSize: 11, fontWeight: '600', paddingHorizontal: 8, paddingVertical: 5, borderRadius: 10, overflow: 'hidden' },
  listBadge: { alignSelf: 'center', paddingVertical: 4 },
  detailHeading: { flexDirection: 'row', alignItems: 'center', gap: 13, marginBottom: 10, paddingHorizontal: 4 },
  detailGlyph: { width: 52, height: 52, borderRadius: 16, alignItems: 'center', justifyContent: 'center', borderWidth: 1, borderColor: 'rgba(255,255,255,0.82)' },
  detailTitleWrap: { flex: 1, gap: 6 },
  detailTitle: { fontSize: 21, fontWeight: '600', letterSpacing: -0.5, color: ink },
  detailCard: {
    flexDirection: 'row', paddingVertical: 14, paddingHorizontal: 16, gap: 14, borderRadius: 16,
    backgroundColor: '#fff', borderColor: '#e2e3e6', borderWidth: StyleSheet.hairlineWidth,
  },
  detailCardIcon: { marginTop: 2 },
  detailCardCopy: { flex: 1, gap: 4 },
  detailValue: { color: ink, fontSize: 15, lineHeight: 21 },
})
