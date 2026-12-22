import type { Schedule, ScheduleCreate, SchedulePatch, ScheduleTiming } from './schedules.ts'

export type SimpleScheduleKind = 'at' | 'daily' | 'weekly' | 'every'
export type IntervalUnit = 'minutes' | 'hours' | 'days'
export type ScheduleForm = {
  title: string; prompt: string; kind: SimpleScheduleKind | 'custom'; when: Date; zone: string
  weekdays: number[]; interval: string; unit: IntervalUnit; timingChanged: boolean
}
export type ScheduleField = 'prompt' | 'title' | 'time' | 'weekdays' | 'interval'
export class ScheduleFormError extends Error {
  readonly field: ScheduleField
  constructor(field: ScheduleField, message: string) { super(message); this.field = field }
}
export const intervalSeconds = { minutes: 60, hours: 3600, days: 86400 } as const
export function clockParts(date: Date, zone: string) {
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).formatToParts(date)
  const get = (type: string) => parts.find(part => part.type === type)!.value
  return { date: `${get('year').padStart(4, '0')}-${get('month')}-${get('day')}`, time: `${get('hour')}:${get('minute')}:00` }
}
/** The instant at which clocks in the zone show this local time, for web date fields. */
export function zonedInstant(local: string, zone: string) {
  const wall = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(local) ? Date.parse(local + ':00Z') : NaN
  if (Number.isNaN(wall)) return new Date(NaN)
  const shown = (instant: number) => { const parts = clockParts(new Date(instant), zone); return Date.parse(parts.date + 'T' + parts.time + 'Z') }
  let instant = wall
  // The first pass uses the offset near the wrong instant; the second corrects a clock change.
  for (let pass = 0; pass < 2 && Number.isFinite(instant); pass++) instant += wall - shown(instant)
  return new Date(instant)
}
export function initialScheduleForm(task?: Schedule, now = new Date()): ScheduleForm {
  const record = task?.record
  const nextHour = new Date(now)
  nextHour.setHours(nextHour.getHours() + 1, 0, 0, 0)
  const seconds = record?.everySeconds ?? 3600
  const unit: IntervalUnit = seconds % 86400 === 0 ? 'days' : seconds % 3600 === 0 ? 'hours' : 'minutes'
  const kind = record?.kind === 'after' ? 'at' : record?.kind ?? 'at'
  const editable = kind !== 'cron' && kind !== 'rrule' && !(kind === 'every' && seconds % 60 !== 0)
  return {
    title: record?.title ?? '', prompt: record?.prompt ?? '', kind: editable ? kind as SimpleScheduleKind : 'custom',
    when: record ? new Date(record.scheduledAt) : nextHour,
    zone: record?.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
    weekdays: record?.weekdays?.slice() ?? [((now.getDay() + 6) % 7) + 1],
    interval: editable ? String(seconds / intervalSeconds[unit]) : '1', unit: editable ? unit : 'hours', timingChanged: !task,
  }
}
export function automaticTaskTitle(prompt: string) {
  return Array.from(prompt.trim().split(/\r?\n/).find(line => line.trim())?.trim() ?? '').slice(0, 40).join('')
}
export function formTiming(form: ScheduleForm, now = new Date()): ScheduleTiming {
  const { kind, when, zone, weekdays } = form
  if (kind === 'custom') throw new ScheduleFormError('time', 'Choose a new time.')
  if (kind === 'every') {
    const amount = Number(form.interval)
    const seconds = amount * intervalSeconds[form.unit]
    if (!Number.isSafeInteger(amount) || amount < 1 || !Number.isSafeInteger(seconds) || seconds > 253402300799)
      throw new ScheduleFormError('interval', 'Enter a positive whole-number interval.')
    return { kind, every_seconds: seconds }
  }
  if (!Number.isFinite(when.getTime())) throw new ScheduleFormError('time', 'Choose a valid date and time.')
  if (kind === 'at') {
    const minute = Math.floor(when.getTime() / 60000) * 60000
    if (minute <= now.getTime()) throw new ScheduleFormError('time', 'Choose a time in the future.')
    // The native picker already resolved a real instant, including DST folds.
    return { kind, at: new Date(minute).toISOString() }
  }
  const local = clockParts(when, zone)
  const clock = { time: local.time, time_zone: zone }
  if (kind === 'daily') return { kind, daily: clock }
  if (!weekdays.length) throw new ScheduleFormError('weekdays', 'Select at least one day.')
  return { kind, weekly: { ...clock, weekdays: [...new Set(weekdays)].sort((a, b) => a - b) } }
}
export function scheduleSubmission(form: ScheduleForm, task: Schedule | undefined, mainSessionId: string, now = new Date()): ScheduleCreate | SchedulePatch {
  const prompt = form.prompt.trim(), title = form.title.trim() || automaticTaskTitle(prompt)
  if (!prompt) throw new ScheduleFormError('prompt', 'Enter the task content.')
  if (Array.from(title).length > 120) throw new ScheduleFormError('title', 'Task names can contain up to 120 characters.')
  if (task) {
    const patch: SchedulePatch = {}
    if (title !== task.record.title) patch.title = title
    if (prompt !== task.record.prompt) patch.prompt = prompt
    if (form.timingChanged) patch.timing = formTiming(form, now)
    return patch
  }
  if (!mainSessionId) throw new Error('The main chat could not be prepared.')
  return { title, prompt, timing: formTiming(form, now), target: { kind: 'session', sessionId: mainSessionId } }
}
