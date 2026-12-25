import { useState, type ReactNode } from 'react'
import { Linking, Pressable, StyleSheet, Text, View } from 'react-native'
import { CalendarClock, CalendarDays, Check, ListChecks, Plug } from 'lucide-react-native'
import type { CardDay, CardEvent, ChatCard, ChoiceCard, ConnectCard, DaysCard, ScheduleCard } from '../../../frontend/src/chat/cards/card'
import { chosenLabels, choiceText, dayLabel, eventReply, eventTime } from '../../../frontend/src/chat/cards/replies'
import { useCardReply, useCards, useConnectCard, useScheduleCard } from '../../../frontend/src/chat/cards/useCards'
import { scheduleRule, scheduleTime, type Schedule } from '../../../frontend/src/tasks/schedules'
import type { Controller } from '../api'
import { chatCardSurface } from '../chatAppearance'
import { useLocale } from '../locale'
import { ScheduleEditor } from '../ScheduleEditor'
import { accent, Button, edge, Hint, ink, muted, s, Sheet } from '../ui'

export function CardView({ callId, card, api }: { callId: string; card: ChatCard; api: Controller }) {
  switch (card.component) {
    case 'Choice': return <Choice callId={callId} card={card} />
    case 'Days': return <Days callId={callId} card={card} />
    case 'Schedule': return <ScheduledTask card={card} api={api} />
    case 'Connect': return <Connect card={card} />
    case 'Text': return <Text selectable style={s.body}>{card.text}</Text>
  }
}

/** The frame that every card shares. */
export function CardFrame({ icon: Icon, title, note, children }: { icon: typeof Check; title: string; note?: string; children?: ReactNode }) {
  return <View style={styles.card}>
    <View style={s.row}>
      <View style={styles.icon}><Icon size={19} color={accent} strokeWidth={1.8} /></View>
      <View style={styles.fill}><Text accessibilityRole="header" style={styles.title}>{title}</Text>{!!note && <Text accessibilityLiveRegion="polite" style={s.meta}>{note}</Text>}</View>
    </View>
    {children}
  </View>
}

const replyLabels = { accept: 'Accept', decline: 'Decline', remove: 'Remove' } as const

function Choice({ callId, card }: { callId: string; card: ChoiceCard }) {
  const { t } = useLocale()
  const { replies, busy, reply } = useCardReply(callId)
  const [picked, setPicked] = useState<string[]>([])
  const chosen = replies.length ? chosenLabels(card, replies[0]) : undefined
  const marked = chosen ?? picked, disabled = busy || chosen !== undefined
  function pick(label: string) {
    if (!card.multiple) { void reply(label, performance.now()); return }
    setPicked(before => before.includes(label) ? before.filter(item => item !== label) : [...before, label])
  }
  return <CardFrame icon={ListChecks} title={card.title ?? card.text} note={chosen ? t('Chosen') : card.multiple ? t('Choose one or more') : undefined}>
    {card.options.map(({ label, description }) => {
      const selected = marked.includes(label)
      return <Pressable key={label} accessibilityRole={card.multiple ? 'checkbox' : 'button'} accessibilityState={{ selected, disabled, ...(card.multiple && { checked: selected }) }} disabled={disabled} onPress={() => pick(label)}
        style={({ pressed }) => [styles.option, selected && styles.selected, pressed && s.pressed, disabled && !selected && s.disabled]}>
        <View style={styles.fill}><Text style={styles.label}>{label}</Text>{!!description && <Text style={s.meta}>{description}</Text>}</View>
        {selected && <Check size={18} color={accent} />}
      </Pressable>
    })}
    {card.multiple && !chosen && <Button primary label={t('Send')} disabled={busy || !picked.length}
      onPress={() => void reply(choiceText(card.options.map(option => option.label).filter(label => picked.includes(label))), performance.now())} />}
  </CardFrame>
}

function Days({ callId, card }: { callId: string; card: DaysCard }) {
  const { t, language } = useLocale()
  const title = card.title ?? (card.days.length === 1 ? dayLabel(card.days[0].date, language) : t('Your days'))
  return <CardFrame icon={CalendarDays} title={title} note={card.timeZone}>
    {card.days.map((day, index) => <View key={day.date} style={[styles.day, index > 0 && styles.nextDay]}>
      {title !== dayLabel(day.date, language) && <Text style={styles.label}>{dayLabel(day.date, language)}</Text>}
      {day.events.map((event, position) => <EventRow key={position} callId={callId} day={day} event={event} />)}
      {!day.events.length && <Text style={s.meta}>{t('Nothing planned')}</Text>}
    </View>)}
  </CardFrame>
}

function EventRow({ callId, day, event }: { callId: string; day: CardDay; event: CardEvent }) {
  const { t, language } = useLocale()
  const { replies, busy, reply } = useCardReply(callId)
  const { url } = event
  return <View style={{ gap: 2 }}>
    <Text style={s.meta}>{eventTime(day, event, t, language)}</Text>
    <Text style={styles.label}>{event.title}</Text>
    {!!event.location && <Text style={s.meta}>{event.location}</Text>}
    {!!event.note && <Text style={s.meta}>{event.note}</Text>}
    {(!!url || event.replies.length > 0) && <View style={styles.actions}>
      {!!url && <Action role="link" label={t('Open')} about={event.title} onPress={() => { void Linking.openURL(url).catch(() => {}) }} />}
      {event.replies.map(kind => {
        const text = eventReply(kind, day, event, t, language), sent = replies.includes(text)
        return <Action key={kind} label={t(replyLabels[kind])} sent={sent} about={event.title} disabled={busy || sent} onPress={() => void reply(text, performance.now())} />
      })}
    </View>}
  </View>
}

function Action({ label, about, role = 'button', disabled, sent, onPress }: { label: string; about: string; role?: 'button' | 'link'; disabled?: boolean; sent?: boolean; onPress: () => void }) {
  return <Pressable accessibilityRole={role} accessibilityLabel={label + ': ' + about} accessibilityState={{ disabled, selected: sent }} disabled={disabled} onPress={onPress}
    style={({ pressed }) => [styles.action, pressed && s.pressed, disabled && s.disabled]}>{sent && <Check size={15} color={accent} />}<Text style={s.caption}>{label}</Text></Pressable>
}

function ScheduledTask({ card, api }: { card: ScheduleCard; api: Controller }) {
  const { t, language } = useLocale()
  const { task, deleted, failed, busy, notice, load, pause, run } = useScheduleCard(card.scheduleId)
  // The version an edit started from, so that saving cannot undo a change made elsewhere.
  const [editing, setEditing] = useState<Schedule>()
  if (!task) return <CardFrame icon={CalendarClock} title={card.text} note={t(deleted ? 'This task was deleted.' : failed ? 'Could not load tasks. Try again.' : 'Loading…')}>
    {failed && <Button label={t('Retry')} onPress={() => void load()} />}
  </CardFrame>
  const held = busy || Boolean(task.executionActive)
  return <CardFrame icon={CalendarClock} title={task.record.title} note={[scheduleRule(task, language, t),
    task.status === 'active' ? t('Next run') + ' ' + scheduleTime(task.record.scheduledAt, language, task.record.timeZone) : t(task.status === 'paused' ? 'Paused' : 'Completed')].join(' · ')}>
    {notice && <Hint error={notice.failed}>{t(notice.text)}</Hint>}
    <View style={styles.actions}>
      <Action label={t('Run now')} about={task.record.title} disabled={held} onPress={() => void run()} />
      {task.status !== 'ended' && <>
        <Action label={t(task.status === 'active' ? 'Pause task' : 'Resume task')} about={task.record.title} disabled={held} onPress={() => void pause()} />
        <Action label={t('Edit task')} about={task.record.title} disabled={held} onPress={() => setEditing(task)} />
      </>}
    </View>
    {editing && <Sheet title={t('Edit task')} onClose={() => { setEditing(undefined); void load() }}>{afterClose =>
      <ScheduleEditor api={api} task={editing} onSaved={() => afterClose(() => {})} onCancel={() => afterClose(() => {})} />}</Sheet>}
  </CardFrame>
}

function Connect({ card }: { card: ConnectCard }) {
  const { t } = useLocale()
  const { openConnections } = useCards()
  const { loaded, failed, service, account, load } = useConnectCard(card.service)
  const connected = account?.status === 'connected'
  if (loaded && !service) return <Text selectable style={s.body}>{card.text}</Text>
  const status = connected ? [t('Connected'), account.account].filter(Boolean).join(' · ') : account?.status === 'signin' ? t('Sign-in needed')
    : account?.status === 'failed' ? t('Needs attention') : account ? t('Connecting…') : service ? t(service.about) : failed ? t('Could not load connections.') : t('Loading…')
  return <CardFrame icon={connected ? Check : Plug} title={service?.name ?? card.text} note={status}>
    {!!card.reason && !connected && <Text style={s.body}>{card.reason}</Text>}
    {service && !connected && <Button primary label={t(account?.status === 'signin' ? 'Sign in' : account ? 'Open connections' : 'Connect')} onPress={openConnections} />}
    {failed && !service && <Button label={t('Retry')} onPress={() => void load()} />}
  </CardFrame>
}

const styles = StyleSheet.create({
  card: { ...chatCardSurface, width: 420, maxWidth: '100%', alignSelf: 'flex-start', padding: 14, gap: 12 },
  icon: { width: 36, height: 36, borderRadius: 11, alignItems: 'center', justifyContent: 'center', backgroundColor: '#ffffff' },
  fill: { flex: 1, minWidth: 0 },
  title: { color: ink, fontSize: 16, lineHeight: 22, fontWeight: '600' },
  label: { color: ink, fontSize: 15, lineHeight: 21, fontWeight: '500' },
  option: { minHeight: 48, flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 14, paddingVertical: 10, borderRadius: 14, borderWidth: 1, borderColor: edge, backgroundColor: '#ffffff' },
  selected: { borderColor: accent },
  day: { gap: 10 },
  nextDay: { paddingTop: 12, borderTopWidth: StyleSheet.hairlineWidth, borderColor: muted },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: 8, paddingTop: 4 },
  action: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 6, paddingHorizontal: 14, borderRadius: 14, backgroundColor: '#ffffff' },
})
