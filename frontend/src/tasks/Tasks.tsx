import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowLeft, ArrowUpRight, CalendarClock, CalendarDays, CheckCheck, Clock3, FolderOpen, ListChecks, MessageSquare, Pause, Pencil, Play, RefreshCw, Repeat2, Send, Trash2 } from 'lucide-react'
import { APIError, deleteSchedule, editSchedule, getTopics, pauseDuty, removeDuty, request, runSchedule } from '../api/controller'
import { useLocale } from '../locale'
import type { TranscriptCache } from '../chat/transcriptCache'
import { dutyProblem, taskPlace, unscheduledDuties, type Topic } from './duties'
import { byTopic } from '../topics/filter'
import { TopicFilter } from '../topics/TopicFilter'
import { DutyDetail, DutyNews, TaskFact, TopicFact } from './DutyDetail'
import { ScheduleEditor } from './ScheduleEditor'
import { scheduleGroup, scheduleProblem, scheduleRule, scheduleSession, scheduleTime, type Schedule } from './schedules'

export function Tasks({ userId, cache, topic, onTopic, onChat }: { userId: string; cache: TranscriptCache; topic?: string; onTopic: (slug?: string) => void; onChat: (id: string) => void }) {
  const { t, language } = useLocale()
  const [allTasks, setTasks] = useState<Schedule[]>([])
  const [topics, setTopics] = useState<Topic[]>([])
  const [tab, setTab] = useState<'upcoming' | 'completed'>('upcoming')
  const [selected, select] = useState<string>()
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<Schedule>()
  const [changing, setChanging] = useState(false)
  const [notice, setNotice] = useState<{ id: string; text: string; failed?: boolean }>()
  const [clock, setClock] = useState(Date.now)
  const inFlight = useRef<AbortController | undefined>(undefined)
  const load = useCallback(async () => {
    inFlight.current?.abort()
    const controller = new AbortController()
    inFlight.current = controller
    setBusy(true)
    const [page, places] = await Promise.allSettled([
      request<{ tasks: Schedule[] }>('/v1/host/schedules', { signal: controller.signal }, userId), getTopics(userId, controller.signal),
    ])
    if (controller.signal.aborted) return
    // One list is still of use when the other cannot be read.
    if (page.status === 'fulfilled') setTasks(page.value.tasks ?? [])
    if (places.status === 'fulfilled') setTopics(places.value.topics)
    setError(page.status === 'rejected' ? 'Could not load tasks. Try again.' : places.status === 'rejected' ? 'Could not load duties. Try again.' : '')
    setBusy(false)
  }, [userId])
  useEffect(() => {
    void load()
    const off = ['@schedule', '@topics'].map(name => cache.subscribe(name, () => { void load() }))
    return () => { off.forEach(stop => stop()); inFlight.current?.abort() }
  }, [cache, load])
  const tasks = byTopic(allTasks, topic)
  const shown = tasks.filter(task => scheduleGroup(task) === tab).sort((a, b) => a.record.scheduledAt.localeCompare(b.record.scheduledAt))
  const allDuties = unscheduledDuties(topics, allTasks).filter(row => !topic || row.topic.slug === topic), duties = tab === 'upcoming' ? allDuties : []
  const openDuty = duties.find(({ duty }) => duty.path === selected) ?? (shown.length ? undefined : duties[0])
  const task = openDuty ? undefined : shown.find(task => task.record.id === selected) ?? shown[0]
  const place = task && taskPlace(task, topics), resting = Boolean(place?.resting)
  const linked = task && scheduleSession(task)
  const held = Boolean(task?.executionActive), runAgainAt = task?.deliveryFloorEndsAt ? Date.parse(task.deliveryFloorEndsAt) : 0
  const limited = runAgainAt > clock
  useEffect(() => {
    if (!limited) return
    const timer = setTimeout(() => setClock(Date.now()), Math.min(2 ** 31 - 1, runAgainAt - Date.now() + 50))
    return () => clearTimeout(timer)
  }, [limited, runAgainAt, clock])
  async function change(id: string, action: () => Promise<unknown>, done = '', problem: (code?: string) => string = scheduleProblem) {
    setChanging(true)
    setNotice(undefined)
    try {
      await action()
      if (done) setNotice({ id, text: done })
    } catch (cause) { setNotice({ id, text: problem(cause instanceof APIError ? cause.message : undefined), failed: true }) }
    await load()
    setClock(Date.now())
    setChanging(false)
  }
  const status = { active: 'Active', paused: 'Paused', ended: 'Completed' }
  return <section className={'tasks-page page-enter' + (selected ? ' task-detail-open' : '')}>
    <div className="page-intro"><div><h1>{t('Tasks')}</h1><p>{t('Scheduled work, all in one place.')}</p></div><button className="icon-button" title={t('Refresh tasks')} aria-label={t('Refresh tasks')} disabled={busy} onClick={() => void load()}><RefreshCw size={18} className={busy ? 'spinner' : ''} /></button></div>
    <TopicFilter topic={topic} onTopic={slug => { select(undefined); onTopic(slug) }} />
    <div className="task-tabs" role="tablist" aria-label={t('Tasks')}>{(['upcoming', 'completed'] as const).map(value => <button key={value} type="button" role="tab" aria-selected={tab === value} onClick={() => { setTab(value); select(undefined) }}>
      {value === 'upcoming' ? <CalendarClock size={16} /> : <CheckCheck size={16} />}{t(value === 'upcoming' ? 'Upcoming' : 'Completed')}<span>{tasks.filter(task => scheduleGroup(task) === value).length + (value === 'upcoming' ? allDuties.length : 0)}</span>
    </button>)}</div>
    {error && <p className="feedback" role="alert">{t(error)}</p>}
    {!tasks.length && !allDuties.length && busy ? <div className="page-empty"><CalendarClock size={30} /><p>{t('Loading tasks…')}</p></div> : !shown.length && !duties.length ? <div className="page-empty"><CalendarDays size={32} strokeWidth={1.3} /><h2>{t(tab === 'upcoming' ? 'No upcoming tasks' : 'No completed tasks')}</h2><p>{t(topic ? 'Nothing is planned in this topic.' : 'Ask your agent to schedule something in a conversation.')}</p></div> : <div className="tasks-body">
      <div className="task-list" role="group" aria-label={t(tab === 'upcoming' ? 'Upcoming' : 'Completed')}>{shown.map(item => <button type="button" key={item.record.id} className={'task-row' + (item === task ? ' selected' : '')} onClick={() => select(item.record.id)}>
        <span className="task-row-icon"><CalendarClock size={18} strokeWidth={1.65} /></span><span className="task-row-copy"><strong>{item.record.title}</strong><span>{scheduleRule(item, language, t)}</span><small>{[taskPlace(item, topics).title, item.status === 'active' ? scheduleTime(item.record.scheduledAt, language, item.record.timeZone) : t(status[item.status])].filter(Boolean).join(' · ')}</small></span><ArrowUpRight size={15} />
      </button>)}{duties.map(({ topic, duty }) => <button type="button" key={duty.path} className={'task-row' + (duty === openDuty?.duty ? ' selected' : '')} onClick={() => select(duty.path)}>
        <span className="task-row-icon"><ListChecks size={18} strokeWidth={1.65} /></span><span className="task-row-copy"><strong>{duty.title}</strong><span>{t(duty.problem ? 'This duty cannot run.' : 'When something new comes in')}</span><small>{topic.title} · {t(duty.paused ? 'Paused' : 'Active')}</small></span><ArrowUpRight size={15} />
      </button>)}</div>
      {openDuty && <DutyDetail key={openDuty.duty.path} {...openDuty} changing={changing} notice={notice?.id === openDuty.duty.path ? notice.text : undefined} onBack={() => select(undefined)} onChat={() => onChat(openDuty.topic.sessionId)}
        onPause={() => void change(openDuty.duty.path, () => pauseDuty(userId, openDuty.duty, !openDuty.duty.paused), '', dutyProblem)}
        onRemove={() => void change(openDuty.duty.path, async () => { await removeDuty(userId, openDuty.duty); select(undefined) }, '', dutyProblem)} />}
      {task && <article className="task-detail page-enter" key={task.record.id}>
        <button type="button" className="task-back text-button" onClick={() => select(undefined)}><ArrowLeft size={16} />{t('Tasks')}</button>
        <header className="task-detail-header"><span className="task-detail-icon"><CalendarClock size={25} strokeWidth={1.5} /></span><span className={'status-badge status-' + task.status}>{t(status[task.status])}</span><h2>{task.record.title}</h2></header>
        {editing?.record.id === task.record.id ? <ScheduleEditor userId={userId} task={editing} close={() => { setEditing(undefined); void load() }} /> : <>
        <dl className="task-facts">
          <TaskFact Icon={Clock3} label={t('Next run')} value={task.status === 'active' ? scheduleTime(task.record.scheduledAt, language, task.record.timeZone) : '—'} note={task.record.timeZone} />
          <TaskFact Icon={Repeat2} label={t('Schedule')} value={scheduleRule(task, language, t)} note={task.record.expression || task.record.rrule} />
          {place?.title ? <TopicFact title={place.title} /> : <TaskFact Icon={MessageSquare} label={t('Delivery target')} value={t(task.target?.kind === 'new' ? 'New conversation each time' : task.target?.kind === 'new_once' ? 'Create a conversation once' : 'Existing conversation')} />}
          <TaskFact Icon={Send} label={t('Last delivery')} value={scheduleTime(task.lastDelivery?.deliveredAt, language, task.record.timeZone)} />
          {task.target?.create?.cwd && <TaskFact Icon={FolderOpen} label={t('Working directory')} value={task.target.create.cwd} />}
        </dl>
        <div className="task-prompt"><h3>{t('Instructions')}</h3><p>{task.record.prompt}</p></div>
        <DutyNews duty={place?.duty} timeZone={task.record.timeZone} />
        {resting && <p className="subtle-notice">{t('This topic is archived. Its duties rest until you bring it back.')}</p>}
        {task.executionActive && <p className="subtle-notice">{t('The last delivery is queued or running.')}</p>}
        {limited && !held && <p className="subtle-notice">{t('Run now available from')} {scheduleTime(task.deliveryFloorEndsAt, language, task.record.timeZone)}</p>}
        {notice?.id === task.record.id && <p className={notice.failed ? 'feedback' : 'subtle-notice'} role={notice.failed ? 'alert' : 'status'}>{t(notice.text)}</p>}
        <div className="task-actions">
          {!resting && <button type="button" className="primary-button" disabled={held || limited || changing} onClick={() => void change(task.record.id, () => runSchedule(userId, task.record.id), 'Instructions were delivered to the chat.')}><Send size={15} />{t('Run now')}</button>}
          {linked && !resting && <button type="button" className="model-secondary" onClick={() => onChat(linked)}>{t('Open conversation')}<ArrowUpRight size={15} /></button>}
          {task.status !== 'ended' && !resting && <button type="button" className="model-secondary" disabled={held || changing} onClick={() => void change(task.record.id, () => editSchedule(userId, task, { active: task.status !== 'active' }))}>
            {task.status === 'active' ? <Pause size={15} /> : <Play size={15} />}{t(task.status === 'active' ? 'Pause task' : 'Resume task')}</button>}
          {!resting && <button type="button" className="model-secondary" disabled={held || changing} onClick={() => { setNotice(undefined); select(task.record.id); setEditing(task) }}><Pencil size={15} />{t('Edit task')}</button>}
          <button type="button" className="model-secondary danger" disabled={held || changing} onClick={() => void change(task.record.id, async () => { await deleteSchedule(userId, task); select(undefined) })}><Trash2 size={15} />{t('Delete task')}</button>
        </div>
        </>}
      </article>}
    </div>}
  </section>
}
