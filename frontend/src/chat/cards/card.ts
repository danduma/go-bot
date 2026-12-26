// Cards in a chat. The Host keeps one in the metadata of its show_card result, as
//   { version: 1, component, text, ...fields }
// a single flat A2UI-style component. `text` says the same in words, for clients
// that do not know the component. The model fills in data; Kami owns the layout
// and what each button does, so no field of a card can name an action.

export type CardOption = { label: string; description?: string }
export const eventReplies = ['accept', 'decline', 'remove'] as const
export type EventReply = typeof eventReplies[number]
/** Times are what a clock on the wall shows, HH:MM. An event without a start lasts all day. */
export type CardEvent = { title: string; start?: string; end?: string; location?: string; note?: string; url?: string; replies: EventReply[] }
export type CardDay = { date: string; events: CardEvent[] }

export type ChoiceCard = { component: 'Choice'; text: string; title?: string; multiple: boolean; options: CardOption[] }
export type DaysCard = { component: 'Days'; text: string; title?: string; timeZone?: string; days: CardDay[] }
export type ScheduleCard = { component: 'Schedule'; text: string; scheduleId: string }
export type ConnectCard = { component: 'Connect'; text: string; service: string; reason?: string; permissions?: string[] }
export type TextCard = { component: 'Text'; text: string }
export type ChatCard = ChoiceCard | DaysCard | ScheduleCard | ConnectCard | TextCard

type Fields = Record<string, unknown>
const isFields = (value: unknown): value is Fields => typeof value === 'object' && value !== null && !Array.isArray(value)
const list = (value: unknown) => Array.isArray(value) && value.every(isFields) ? value as Fields[] : undefined
const text = (value: unknown) => typeof value === 'string' && value.trim() ? value.trim() : undefined
// A label is sent as one line of a message.
const line = (value: unknown) => text(value)?.replace(/\s+/g, ' ')
/** Leaves out what is missing, so that a card has only the fields it shows. */
const present = <T extends object>(fields: T) => Object.fromEntries(Object.entries(fields).filter(([, value]) => value !== undefined)) as T

function webAddress(value: unknown) {
  const address = text(value)
  try { return address && /^https?:$/.test(new URL(address).protocol) ? address : undefined } catch { return undefined }
}

function isDate(value: unknown): value is string {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return false
  const date = new Date(value + 'T00:00:00Z')
  return Number.isFinite(date.getTime()) && date.toISOString().startsWith(value)
}
const isTime = (value: unknown) => value === undefined || typeof value === 'string' && /^([01]?\d|2[0-3]):[0-5]\d$/.test(value)

function readOptions(value: unknown) {
  const options = list(value)?.map(option => present({ label: line(option.label) ?? '', description: text(option.description) }))
  const labels = new Set(options?.map(option => option.label))
  return options?.length && labels.size === options.length && !labels.has('') ? options : undefined
}

function readDay(day: Fields): CardDay | undefined {
  const events = list(day.events)
  if (!events || !isDate(day.date) || !events.every(event => line(event.title) && isTime(event.start) && isTime(event.end))) return
  return { date: day.date, events: events.map(event => present({
    title: line(event.title)!, start: event.start as string | undefined, end: event.end as string | undefined,
    location: line(event.location), note: text(event.note), url: webAddress(event.url),
    replies: eventReplies.filter(reply => Array.isArray(event.replies) && event.replies.includes(reply)),
  })) }
}

/** A card this client can show, its text if it cannot, or nothing if there is not even that. */
export function readCard(value: unknown): ChatCard | undefined {
  if (!isFields(value)) return
  const words = text(value.text)
  if (!words) return
  return value.version === 1 && readComponent(value, words) || { component: 'Text', text: words }
}

function readComponent(card: Fields, words: string): ChatCard | undefined {
  switch (card.component) {
    case 'Choice': {
      const options = readOptions(card.options)
      return options && present<ChoiceCard>({ component: 'Choice', text: words, title: text(card.title), multiple: card.multiple === true, options })
    }
    case 'Days': {
      const days = list(card.days)?.map(readDay)
      return days?.length && days.every(day => day !== undefined)
        ? present<DaysCard>({ component: 'Days', text: words, title: text(card.title), timeZone: text(card.timeZone), days }) : undefined
    }
    case 'Schedule': {
      const scheduleId = text(card.scheduleId)
      return scheduleId ? { component: 'Schedule', text: words, scheduleId } : undefined
    }
    case 'Connect': {
      const service = text(card.service)
      return service ? present<ConnectCard>({ component: 'Connect', text: words, service, reason: text(card.reason),
        permissions: Array.isArray(card.permissions) ? card.permissions.filter(item => typeof item === 'string') : undefined }) : undefined
    }
  }
}
