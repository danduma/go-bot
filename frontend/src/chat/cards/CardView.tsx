import { useState, type ReactNode } from 'react'
import { CalendarClock, CalendarDays, Check, ExternalLink, ListChecks, MapPin, Pause, Pencil, Play, Plug, Send } from 'lucide-react'
import { useLocale } from '../../locale'
import { ScheduleEditor } from '../../tasks/ScheduleEditor'
import { scheduleRule, scheduleTime, type Schedule } from '../../tasks/schedules'
import type { CardDay, CardEvent, ChatCard, ChoiceCard, ConnectCard, DaysCard, ScheduleCard } from './card'
import { chosenLabels, choiceText, dayLabel, eventReply, eventTime } from './replies'
import { useCardReply, useCards, useConnectCard, useScheduleCard } from './useCards'
import './cards.css'

export function CardView({ callId, card, userId }: { callId: string; card: ChatCard; userId: string }) {
  switch (card.component) {
    case 'Choice': return <Choice callId={callId} card={card} />
    case 'Days': return <Days callId={callId} card={card} />
    case 'Schedule': return <ScheduledTask card={card} userId={userId} />
    case 'Connect': return <Connect card={card} />
    case 'Text': return <div className="chat-card-text">{card.text}</div>
  }
}

/** The frame that every card shares. */
export function CardFrame({ icon, title, note, children }: { icon: ReactNode; title: string; note?: ReactNode; children?: ReactNode }) {
  return <section className="chat-card" aria-label={title}>
    <header><span className="chat-card-icon" aria-hidden="true">{icon}</span><div><strong>{title}</strong>{note && <small>{note}</small>}</div></header>
    {children}
  </section>
}

const replyLabels = { accept: 'Accept', decline: 'Decline', remove: 'Remove' } as const

function Choice({ callId, card }: { callId: string; card: ChoiceCard }) {
  const { t } = useLocale()
  const { replies, busy, reply } = useCardReply(callId)
  const [picked, setPicked] = useState<string[]>([])
  const chosen = replies.length ? chosenLabels(card, replies[0]) : undefined
  const marked = chosen ?? picked
  function pick(label: string, tapped: number) {
    if (!card.multiple) { void reply(label, tapped); return }
    setPicked(before => before.includes(label) ? before.filter(item => item !== label) : [...before, label])
  }
  return <CardFrame icon={<ListChecks size={17} />} title={card.title ?? card.text} note={chosen ? t('Chosen') : card.multiple ? t('Choose one or more') : undefined}>
    <div className="chat-card-options" role="group" aria-label={card.title ?? card.text}>
      {card.options.map(({ label, description }) => <button key={label} type="button" aria-pressed={marked.includes(label)} disabled={busy || chosen !== undefined}
        onClick={event => pick(label, event.timeStamp)}>
        <span>{label}{description && <small>{description}</small>}</span>{marked.includes(label) && <Check size={16} aria-hidden="true" />}
      </button>)}
    </div>
    {card.multiple && !chosen && <div className="chat-card-actions">
      <button type="button" className="primary-button" disabled={busy || !picked.length}
        onClick={event => void reply(choiceText(card.options.map(option => option.label).filter(label => picked.includes(label))), event.timeStamp)}>{t('Send')}</button>
    </div>}
  </CardFrame>
}

function Days({ callId, card }: { callId: string; card: DaysCard }) {
  const { t, language } = useLocale()
  const title = card.title ?? (card.days.length === 1 ? dayLabel(card.days[0].date, language) : t('Your days'))
  return <CardFrame icon={<CalendarDays size={17} />} title={title} note={card.timeZone}>
    {card.days.map(day => <div key={day.date} className="chat-card-day">
      {title !== dayLabel(day.date, language) && <strong className="chat-card-date">{dayLabel(day.date, language)}</strong>}
      {day.events.map((event, index) => <EventRow key={index} callId={callId} day={day} event={event} />)}
      {!day.events.length && <small>{t('Nothing planned')}</small>}
    </div>)}
  </CardFrame>
}

function EventRow({ callId, day, event }: { callId: string; day: CardDay; event: CardEvent }) {
  const { t, language } = useLocale()
  const { replies, busy, reply } = useCardReply(callId)
  return <div className="chat-card-event" role="group" aria-label={event.title}>
    <span className="chat-card-time">{eventTime(day, event, t, language)}</span>
    <div>
      <span className="chat-card-event-title">{event.title}</span>
      {event.location && <small><MapPin size={12} aria-hidden="true" /> {event.location}</small>}
      {event.note && <small>{event.note}</small>}
      {(event.url || event.replies.length > 0) && <div className="chat-card-links">
        {event.url && <a href={event.url} target="_blank" rel="noreferrer">{t('Open')}<ExternalLink size={12} aria-hidden="true" /></a>}
        {event.replies.map(kind => {
          const text = eventReply(kind, day, event, t, language), sent = replies.includes(text)
          return <button key={kind} type="button" aria-pressed={sent} disabled={busy || sent} onClick={click => void reply(text, click.timeStamp)}>{sent && <Check size={12} aria-hidden="true" />}{t(replyLabels[kind])}</button>
        })}
      </div>}
    </div>
  </div>
}

function ScheduledTask({ card, userId }: { card: ScheduleCard; userId: string }) {
  const { t, language } = useLocale()
  const { task, deleted, failed, busy, notice, load, pause, run } = useScheduleCard(card.scheduleId)
  // The version an edit started from, so that saving cannot undo a change made elsewhere.
  const [editing, setEditing] = useState<Schedule>()
  if (!task) return <CardFrame icon={<CalendarClock size={17} />} title={card.text} note={deleted ? t('This task was deleted.') : failed ? t('Could not load tasks. Try again.') : t('Loading…')}>
    {failed && <div className="chat-card-actions"><button type="button" className="model-secondary" onClick={() => void load()}>{t('Retry')}</button></div>}
  </CardFrame>
  const held = busy || Boolean(task.executionActive)
  return <CardFrame icon={<CalendarClock size={17} />} title={task.record.title} note={[scheduleRule(task, language, t),
    task.status === 'active' ? t('Next run') + ' ' + scheduleTime(task.record.scheduledAt, language, task.record.timeZone) : t(task.status === 'paused' ? 'Paused' : 'Completed')].join(' · ')}>
    {editing ? <ScheduleEditor userId={userId} task={editing} close={() => { setEditing(undefined); void load() }} /> : <>
      {notice && <div className={notice.failed ? 'feedback' : 'subtle-notice'} role={notice.failed ? 'alert' : 'status'}>{t(notice.text)}</div>}
      <div className="chat-card-actions">
        <button type="button" className="model-secondary" disabled={held} onClick={() => void run()}><Send size={14} />{t('Run now')}</button>
        {task.status !== 'ended' && <>
          <button type="button" className="model-secondary" disabled={held} onClick={() => void pause()}>{task.status === 'active' ? <Pause size={14} /> : <Play size={14} />}{t(task.status === 'active' ? 'Pause task' : 'Resume task')}</button>
          <button type="button" className="model-secondary" disabled={held} onClick={() => setEditing(task)}><Pencil size={14} />{t('Edit task')}</button>
        </>}
      </div>
    </>}
  </CardFrame>
}

function Connect({ card }: { card: ConnectCard }) {
  const { t } = useLocale()
  const { openConnections } = useCards()
  const { loaded, failed, service, account, load } = useConnectCard(card.service)
  const connected = account?.status === 'connected'
  if (loaded && !service) return <div className="chat-card-text">{card.text}</div>
  const status = connected ? [t('Connected'), account.account].filter(Boolean).join(' · ') : account?.status === 'signin' ? t('Sign-in needed')
    : account?.status === 'failed' ? t('Needs attention') : account ? t('Connecting…') : service ? t(service.about) : failed ? t('Could not load connections.') : t('Loading…')
  return <CardFrame icon={connected ? <Check size={17} /> : <Plug size={17} />} title={service?.name ?? card.text} note={status}>
    {card.reason && !connected && <div className="chat-card-reason">{card.reason}</div>}
    {service && !connected && <div className="chat-card-actions"><button type="button" className="primary-button" onClick={openConnections}>{t(account?.status === 'signin' ? 'Sign in' : account ? 'Open connections' : 'Connect')}</button></div>}
    {failed && !service && <div className="chat-card-actions"><button type="button" className="model-secondary" onClick={() => void load()}>{t('Retry')}</button></div>}
  </CardFrame>
}
