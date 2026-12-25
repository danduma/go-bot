import { ArrowLeft, ArrowUpRight, Clock3, Hash, Inbox, ListChecks, Pause, Play, Trash2, type LucideIcon } from 'lucide-react'
import { useLocale } from '../locale'
import type { Duty, PlacedDuty } from './duties'
import { scheduleTime } from './schedules'

export function TaskFact({ Icon, label, value, note }: { Icon: LucideIcon; label: string; value: string; note?: string }) {
  return <div><Icon size={17} strokeWidth={1.6} /><dt>{label}</dt><dd>{value}{note && <small>{note}</small>}</dd></div>
}
export function TopicFact({ title }: { title: string }) {
  const { t } = useLocale()
  return <TaskFact Icon={Hash} label={t('Topic')} value={title} />
}
/** Why a duty does not run, and what came of it the last time. */
export function DutyNews({ duty, timeZone }: { duty?: Duty; timeZone?: string }) {
  const { t, language } = useLocale()
  const last = duty?.lastResult
  return <>
    {duty?.problem && <p className="feedback" role="alert">{t('This duty cannot run.')} {t(duty.problem)}</p>}
    {last && <div className="task-prompt"><h3>{t('Last result')} · {t(last.outcome === 'failed' ? 'Failed' : 'Completed')} · {scheduleTime(last.at, language, timeZone)}</h3>{(last.error || last.text) && <p>{[last.error, last.text].filter(Boolean).join('\n\n')}</p>}</div>}
  </>
}

/** A duty that has no task of its own, because it follows the news or its times cannot be followed. */
export function DutyDetail({ topic, duty, changing, notice, onBack, onChat, onPause, onRemove }: PlacedDuty & {
  changing: boolean; notice?: string; onBack: () => void; onChat: () => void; onPause: () => void; onRemove: () => void
}) {
  const { t } = useLocale()
  return <article className="task-detail page-enter">
    <button type="button" className="task-back text-button" onClick={onBack}><ArrowLeft size={16} />{t('Tasks')}</button>
    <header className="task-detail-header"><span className="task-detail-icon"><ListChecks size={25} strokeWidth={1.5} /></span><span className={'status-badge status-' + (duty.paused ? 'paused' : 'active')}>{t(duty.paused ? 'Paused' : 'Active')}</span><h2>{duty.title}</h2></header>
    <dl className="task-facts">
      {duty.when === 'news' ? <TaskFact Icon={Inbox} label={t('When to run')} value={t('When something new comes in')} /> : <TaskFact Icon={Clock3} label={t('When to run')} value={duty.schedule || '—'} />}
      <TopicFact title={topic.title} />
    </dl>
    <div className="task-prompt"><h3>{t('Instructions')}</h3><p>{duty.instructions}</p></div>
    <DutyNews duty={duty} />
    {notice && <p className="feedback" role="alert">{t(notice)}</p>}
    <div className="task-actions">
      <button type="button" className="model-secondary" onClick={onChat}>{t('Open conversation')}<ArrowUpRight size={15} /></button>
      <button type="button" className="model-secondary" disabled={changing} onClick={onPause}>{duty.paused ? <Play size={15} /> : <Pause size={15} />}{t(duty.paused ? 'Resume duty' : 'Pause duty')}</button>
      <button type="button" className="model-secondary danger" disabled={changing} onClick={onRemove}><Trash2 size={15} />{t('Remove duty')}</button>
    </div>
  </article>
}
