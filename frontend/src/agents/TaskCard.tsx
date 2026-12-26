import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { ChevronDown, Square } from 'lucide-react'
import { Bit } from '../bots/Bit'
import { useChief } from '../bots/chief'
import { teamLooks } from '../bots/looks'
import type { Character } from '../bots/bits'
import { CardFrame } from '../chat/cards/CardView'
import { MarkdownText } from '../chat/MarkdownText'
import { useLocale } from '../locale'
import { reason } from '../settings/reason'
import type { AgentTask, AgentTaskDetail } from '../api/agentCalls'
import { taskActive } from './AgentsManager'
import { elapsed, taskFailure, taskPose, taskState, workerText } from './text'
import { taskLog } from './taskLog'
import { useAgents, useNow, useTask, useTaskDetail } from './useAgents'
import './agents.css'

/** The bots of a task, its orchestrator first. */
export function useTeam(task?: AgentTask) {
  const { look } = useChief(), key = task && [task, ...task.helpers ?? []].map(item => item.task.id + ' ' + item.task.job).join('\n')
  return useMemo(() => task ? teamLooks([task, ...task.helpers ?? []].map(({ task: { id, job } }) => ({ id, job })), look.colour) : [], [key, look.colour])
}
/** What a task does now and for how long it has been at it. */
export function TaskStatus({ task }: { task: AgentTask }) {
  const { t } = useLocale(), active = taskActive(task), now = useNow(active)
  return <span className="agent-task-status">{taskState(task, t)}{active && task.since && <> · <time>{elapsed(now - Date.parse(task.since))}</time></>}</span>
}

/** One task of the coding agents and its helpers. The owner tells Kami what should change. */
export const TaskCard = memo(function TaskCard({ id }: { id: string }) {
  const { t, language } = useLocale(), manager = useAgents(), task = useTask(id), looks = useTeam(task)
  const [open, setOpen] = useState(false), [stopping, setStopping] = useState(false), [error, setError] = useState('')
  const alive = useRef(true)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  if (!task) return null
  const active = taskActive(task), failure = taskFailure(task, t, language)
  async function stop() {
    setStopping(true); setError('')
    try { await manager!.stopTask(id) }
    catch (failure) { if (alive.current) setError(reason(failure, t('The task could not be stopped. Try again.'))) }
    finally { if (alive.current) setStopping(false) }
  }
  return <div className="message agent-task" data-request={id} tabIndex={-1}><CardFrame icon={<Bit look={looks[0]} state={taskPose[task.state]} size={34} still={!active} />} title={t(task.task.job)} note={task.task.description}>
    <div className="agent-task-now">
      <TaskStatus task={task} />
      {active && task.step && <span className="agent-task-step">{task.step}</span>}
      {task.questions?.map(question => <p key={question.id}>{question.title}</p>)}
      {failure && <p>{failure}</p>}
    </div>
    {!!task.helpers?.length && <ul className="agent-helpers" aria-label={t('Helpers')}>
      {task.helpers.map((helper, index) => <Helper key={helper.task.id} task={helper} look={looks[index + 1]} />)}
    </ul>}
    {task.agent && <small>{workerText(task.agent)}</small>}
    {error && <p role="alert" className="feedback">{error}</p>}
    {open && <TaskLog id={id} />}
    <div className="chat-card-actions">
      <button type="button" className="text-button agent-task-more" aria-expanded={open} onClick={() => setOpen(!open)}>{t(open ? 'Hide the work' : task.state === 'completed' ? 'Show the result' : 'Show the work')} <ChevronDown size={14} aria-hidden="true" /></button>
      {active && <button type="button" className="model-secondary" disabled={stopping} onClick={() => { void stop() }}><Square size={12} aria-hidden="true" /> {t(stopping ? 'Stopping…' : 'Stop')}</button>}
    </div>
  </CardFrame></div>
})

function Helper({ task, look }: { task: AgentTask; look: Character }) {
  const { t } = useLocale(), active = taskActive(task)
  return <li title={task.task.description}>
    <Bit look={look} state={taskPose[task.state]} size={28} still={!active} />
    <div><strong>{t(task.task.job)}</strong><TaskStatus task={task} />{active && task.step && <span className="agent-task-step">{task.step}</span>}{task.agent && <small>{workerText(task.agent)}</small>}</div>
  </li>
}

function TaskLog({ id }: { id: string }) {
  const { t } = useLocale(), { called } = useChief(), detail = useTaskDetail(id)
  if (!detail) return <p role="status" className="agent-log-empty">{t('Loading…')}</p>
  const result = detail.result?.content.flatMap(part => part.text ?? []).join('\n\n')
  const log = taskLog(detail.messages ?? [], result)
  return <div className="agent-log">
    {result && <section aria-label={t('Result')}><h4>{t('Result')}</h4><div className="markdown"><MarkdownText text={result} /></div></section>}
    {!!detail.talk?.length && <Talk talk={detail.talk} />}
    {log.length > 0 && <section aria-label={t('Log')}><h4>{t('Log')}</h4>{log.map(({ by, text }, index) => by === 'tool' ? <code key={index} className="agent-did">{text}</code>
      : <div key={index} className="markdown agent-said">{by === 'kami' && <small>{called}</small>}<MarkdownText text={text} /></div>)}</section>}
    {!!detail.changed?.length && <section aria-label={t('Changed files')}><h4>{t('Changed files')}</h4><ul className="agent-files">{detail.changed.map(file => <li key={file}>{file}</li>)}</ul></section>}
    {detail.changedError && <p className="feedback">{detail.changedError}</p>}
    {!result && !detail.talk?.length && !log.length && <p className="agent-log-empty">{t('Nothing to show yet.')}</p>}
  </div>
}

function Talk({ talk }: { talk: NonNullable<AgentTaskDetail['talk']> }) {
  const { t, language } = useLocale()
  return <section aria-label={t('Messages between agents')}><h4>{t('Messages between agents')}</h4><ol className="agent-talk">
    {talk.map((item, index) => <li key={index}>
      <small>{t('{from} to {to}', { from: t(item.fromName), to: t(item.toName) })} · <time dateTime={item.at}>{new Date(item.at).toLocaleTimeString(language, { hour: 'numeric', minute: '2-digit' })}</time>{item.state === 'failed' && <> · {t('Not delivered')}</>}</small>
      <div>{item.text}</div>
    </li>)}
  </ol></section>
}
