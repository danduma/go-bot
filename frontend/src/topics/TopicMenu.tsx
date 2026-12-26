import { useEffect, useState } from 'react'
import { CalendarClock, Goal as GoalIcon, Hash, MessageSquare } from 'lucide-react'
import { HeaderMenu } from '../agents/HeaderMenus'
import { APIError, pauseDuty, request } from '../api/controller'
import { AppIcon } from '../apps/AppIcon'
import { useKnownApps } from '../apps/placesContext'
import type { Goal } from '../board/board'
import { useLocale } from '../locale'
import { dutyProblem, type Duty, type Topic } from '../tasks/duties'
import { scheduleGroup, scheduleTime, type Schedule } from '../tasks/schedules'
import { byTopic } from './filter'
import { useTopics } from './useTopics'
import './topics.css'

type Go = { chat: (id: string) => void; goals: (topic: string) => void; tasks: (topic: string) => void; app: (id: string) => void }

/** Stands in the header of a topic's chats, and opens what belongs to the topic. */
export function TopicMenu({ userId, topic, chat, go }: { userId: string; topic: Topic; chat: string; go: Go }) {
  const { t } = useLocale()
  return <HeaderMenu icon={<><Hash size={17} /><span className="topic-menu-name">{topic.title}</span></>} label={t('Topic: {name}', { name: topic.title })} title={topic.title} count={0}>{close =>
    <TopicPanel userId={userId} topic={topic} chat={chat} go={go} close={close} />}</HeaderMenu>
}

function TopicPanel({ userId, topic, chat, go, close }: { userId: string; topic: Topic; chat: string; go: Go; close: () => void }) {
  const { t } = useLocale(), apps = byTopic(useKnownApps(), topic.slug)
  const [goals, setGoals] = useState<number>(), [tasks, setTasks] = useState<number>(), [failed, setFailed] = useState(false)
  useEffect(() => {
    const abort = new AbortController(), options = { signal: abort.signal }
    const problem = () => { if (!abort.signal.aborted) setFailed(true) }
    request<{ goals: Goal[] }>('/v1/board', options, userId).then(board => setGoals(byTopic(board.goals, topic.slug).filter(goal => !goal.done).length)).catch(problem)
    request<{ tasks: Schedule[] }>('/v1/host/schedules', options, userId).then(page => setTasks(byTopic(page.tasks ?? [], topic.slug).filter(task => scheduleGroup(task) === 'upcoming').length)).catch(problem)
    return () => abort.abort()
  }, [userId, topic.slug])
  const leave = (action: () => void) => () => { close(); action() }
  return <div className="topic-panel">
    {failed && <p role="alert">{t('Some of this could not be loaded.')}</p>}
    <ul>
      {chat !== topic.sessionId && <li><button type="button" onClick={leave(() => go.chat(topic.sessionId))}><MessageSquare size={17} aria-hidden="true" /><span><strong>{t('Chat of the topic')}</strong></span></button></li>}
      <li><button type="button" onClick={leave(() => go.goals(topic.slug))}><GoalIcon size={17} aria-hidden="true" /><span><strong>{t('Goals')}{goals !== undefined && ' (' + goals + ')'}</strong></span></button></li>
      <li><button type="button" onClick={leave(() => go.tasks(topic.slug))}><CalendarClock size={17} aria-hidden="true" /><span><strong>{t('Tasks')}{tasks !== undefined && ' (' + tasks + ')'}</strong></span></button></li>
      {apps.map(app => <li key={app.id}><button type="button" onClick={leave(() => go.app(app.id))}><AppIcon app={app} size={17} /><span><strong>{app.title}</strong>{app.tile && <small>{app.tile}</small>}</span></button></li>)}
    </ul>
    <h3>{t('Duties')}</h3>
    {topic.duties.length ? <ul>{topic.duties.map(duty => <DutyRow key={duty.path} userId={userId} duty={duty} />)}</ul> : <p>{t('No duties yet. Tell Kami what to do here without being asked.')}</p>}
  </div>
}

function DutyRow({ userId, duty }: { userId: string; duty: Duty }) {
  const { t, language } = useLocale(), topics = useTopics(), last = duty.lastResult
  // The switch shows what was chosen until the list from the Host says the same.
  const [chosen, setChosen] = useState<boolean>(), [problem, setProblem] = useState('')
  const paused = chosen ?? duty.paused
  useEffect(() => { setChosen(undefined) }, [duty])
  async function change(next: boolean) {
    setChosen(next); setProblem('')
    try { await pauseDuty(userId, duty, next); topics.refresh() }
    catch (error) { setChosen(undefined); setProblem(dutyProblem(error instanceof APIError ? error.message : undefined)); topics.refresh() }
  }
  return <li className="topic-duty">
    <div><strong>{duty.title}</strong>
      <small>{t(paused ? 'Paused' : 'Active')} · {duty.when === 'news' ? t('When something new comes in') : duty.nextRun && !paused ? t('Next run') + ' ' + scheduleTime(duty.nextRun, language) : duty.schedule}</small>
      {duty.problem && <small role="alert">{t('This duty cannot run.')} {t(duty.problem)}</small>}
      <small className="topic-duty-result">{last ? <>{t('Last result')} · {t(last.outcome === 'failed' ? 'Failed' : 'Completed')} · {scheduleTime(last.at, language)}{(last.error || last.text) && ' · ' + (last.error || last.text)}</> : t('No result yet')}</small>
      {problem && <small role="alert">{t(problem)}</small>}</div>
    <label className="proactive-switch"><input type="checkbox" role="switch" aria-label={t('Run this duty: {name}', { name: duty.title })} checked={!paused} disabled={chosen !== undefined} onChange={event => void change(!event.target.checked)} /><span aria-hidden="true" /></label>
  </li>
}
