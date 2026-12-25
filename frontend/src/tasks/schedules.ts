import { weekdayLabels } from '../i18n/format.ts'

export type ScheduleState = 'active' | 'paused' | 'ended'
export type ScheduleKind = 'after' | 'at' | 'every' | 'daily' | 'weekly' | 'cron' | 'rrule'
export type ScheduleTarget = { kind: 'session' | 'new' | 'new_once'; sessionId?: string; create?: { cwd?: string; agentPreset?: string } }
export type ScheduleReceipt = { scheduledAt: string; deliveredAt: string; messageId: string; targetSessionId?: string; prompt?: string }
export type Schedule = {
  record: { id: string; title: string; prompt: string; kind: ScheduleKind; scheduledAt: string; time?: string; timeZone?: string; weekdays?: number[]; expression?: string; afterSeconds?: number; everySeconds?: number; rrule?: string }
  status: ScheduleState
  target?: ScheduleTarget
  sessionId?: string
  /** Slug of its topic, and the note of the duty it follows. */
  topic?: string
  duty?: string
  updatedAt?: string
  lastDelivery?: ScheduleReceipt
  executionActive?: boolean
  deliveryFloorEndsAt?: string
}
export type ScheduleTiming =
  | { kind: 'after'; after_seconds: number }
  | { kind: 'at'; at: string | { date: string; time: string; time_zone: string } }
  | { kind: 'every'; every_seconds: number }
  | { kind: 'daily'; daily: { time: string; time_zone: string } }
  | { kind: 'weekly'; weekly: { time: string; time_zone: string; weekdays: number[] } }
  | { kind: 'cron'; cron: { expression: string; time_zone: string } }
  | { kind: 'rrule'; rrule: string }
export type SchedulePatch = { title?: string; prompt?: string; timing?: ScheduleTiming; target?: ScheduleTarget; active?: boolean }
export type ScheduleCreate = Required<Omit<SchedulePatch, 'active'>>
/** What to say when changing a schedule fails, from the server's error code. */
export function scheduleProblem(code?: string) {
  switch (code) {
    case 'schedule_conflict': return 'The task changed. Reopen it before editing.'
    case 'schedule_execution_pending': return 'The task is queued, running, or still within the minimum interval.'
    case 'schedule_not_found': return 'This task was deleted.'
    case 'schedule_input_invalid': return 'Check the task content and timing.'
    default: return 'The task operation failed. Try again.'
  }
}
export function scheduleGroup(task: Schedule) { return task.status === 'ended' ? 'completed' : 'upcoming' }
export function scheduleSession(task: Schedule) {
  return task.target?.kind === 'session' ? task.target.sessionId : task.lastDelivery?.targetSessionId ?? task.sessionId
}
export function scheduleTime(value: string | undefined, language: string, timeZone?: string) {
  const date = value ? new Date(value) : null
  return date && Number.isFinite(date.getTime()) && date.getFullYear() > 1
    ? date.toLocaleString(language, { timeZone, month: 'short', day: 'numeric', year: 'numeric', hour: '2-digit', minute: '2-digit' }) : '—'
}
export function scheduleRule(task: Schedule, language: string, t: (value: string) => string) {
  const rule = task.record
  if (rule.kind === 'after' || rule.kind === 'at') return t('One time')
  if (rule.kind === 'every') {
    const seconds = rule.everySeconds ?? 0
    const unit = seconds % 3600 === 0 ? ['hours', 3600] as const : seconds % 60 === 0 ? ['minutes', 60] as const : ['seconds', 1] as const
    return t('Every') + ' ' + seconds / unit[1] + ' ' + t(unit[0])
  }
  if (rule.kind === 'daily' || rule.kind === 'weekly') {
    const dayNames = weekdayLabels(language)
    return [t(rule.kind === 'daily' ? 'Daily' : 'Weekly'), rule.weekdays?.map(day => dayNames[day - 1]).join(' · '), rule.time?.slice(0, 5)].filter(Boolean).join(' · ')
  }
  return t('Custom rule')
}
