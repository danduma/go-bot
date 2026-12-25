import type { PlaybackView } from './textPlayback'
import type { QueueItem, Transcript } from './transcript'
import { splitReplies } from './replies.ts'

/** What a person waits for after sending a message, in the usual order. */
export const marks = ['bubble', 'sign', 'emoji', 'text', 'finished'] as const
export type Mark = typeof marks[number]

/** `queued` messages waited for an earlier answer, and `files` for an upload. */
export type Kind = 'plain' | 'queued' | 'files'

/** Why a measurement ended. Marks after that point are missing, because a later
 *  number would also count something else than Kami:
 *  - cut: the answer was stopped or failed
 *  - unsent: the Host did not take the message
 *  - joined: the message was added to an answer that was already running
 *  - asked: Kami waited for the owner
 *  - reconnected: the connection was lost
 *  - left: the chat was no longer in view, or the page was closed */
export type End = 'finished' | 'cut' | 'unsent' | 'joined' | 'asked' | 'reconnected' | 'left'

/** Milliseconds from the tap to the frame that showed each part. It names no
 *  message or chat, so nobody can look up what it was about. */
export type Timing = { kind: Kind; end: End } & Partial<Record<Mark, number>>

/** Something a chat draws: the dots, the bubble of a message, or the end of the answer of a turn. */
export type Part = 'sign' | { id: string } | { turn: number }

/** A part is seen from the first frame that shows more than this much of it.
 *  Chats fade in, and their first frames are still empty to a person. */
const visible = 0.1

/** What a chat has on the screen. */
export type Screen = {
  transcript: Transcript
  playback: PlaybackView
  /** Messages shown as waiting, always in view. */
  queue: QueueItem[]
  /** An own message that is drawn outside `playback`. */
  pending?: string
  /** The first thing that shows Kami is working. */
  sign: boolean
  /** That sign is the emoji for the message, not the dots or the emoji of a tool. */
  emoji?: boolean
  /** The end of the chat is in view. Asked when the frame is drawn, since a render can still scroll there. */
  following: () => boolean
  connecting: boolean
  /** How much of a part the next frame shows, from 0 to 1, or nothing if it is
   *  not on the page. A client that fades nothing in leaves this out. */
  opacity?: (part: Part) => number | undefined
}

type Seen = Partial<Record<Mark, number | null>> // null: shown, but out of view
type Message = {
  id: string; chat: string; tapped: number; kind: Kind
  /** The turn that was running at the tap. */
  before: number | null
  /** The turn that answers, or until `known` the one that could be. */
  turn?: number
  known: boolean
  /** That turn was already answering another message. */
  joined: boolean
  completed: boolean
  /** Dots that show before the turn is known are for this message. */
  dots: boolean
  looked: boolean
  seen: Seen
  /** Marks of a turn that is not yet known to be the right one. */
  guess: Seen
}
type News = { now: Mark[]; missed: Mark[]; fading: boolean; end?: End }
type Drawn = { message: Message; turn?: number; news: News }

/** Calls `before` when the next frame is about to be drawn, and `after` with the time once it is on the screen. */
export type Paint = (before: () => void, after: (now: number) => void) => void

/** Times the messages sent from this device. Everything here only watches: it
 *  never changes what is sent, received or drawn. */
export class ChatTimings {
  private messages: Message[] = []
  private readonly refused = new Set<string>()
  private screen?: { chat: string; shown: Screen }
  private framed = false
  private readonly paint: Paint
  private readonly save: (timing: Timing) => void
  private readonly flush: () => void
  /** `flush` is called when there may be no later moment to save in. */
  constructor(paint: Paint, save: (timing: Timing) => void, flush: () => void = () => {}) { this.paint = paint; this.save = save; this.flush = flush }

  get open() { return this.messages.length }

  /** A message was sent by hand at `tapped`, on the clock of `performance.now()`. */
  tap(chat: string, id: string, tapped: number, { activeTurn, queue }: Transcript, files: boolean) {
    // The Host may have had a failed message after all, and be ahead of its retry.
    if (this.refused.has(id)) return
    const behind = activeTurn !== null || queue.length > 0
    this.messages.push({ id, chat, tapped, kind: behind ? 'queued' : files ? 'files' : 'plain', before: activeTurn,
      turn: activeTurn ?? undefined, known: false, joined: false, completed: false,
      dots: !behind, looked: false, seen: {}, guess: {} })
  }
  /** The message could not be sent. */
  failed(id: string) {
    this.refused.add(id)
    for (const message of this.messages) if (message.id === id) this.close(message, 'unsent')
  }
  /** The chat is no longer in view, or without one, the whole page or app. */
  leave(chat?: string) {
    for (const message of this.messages) if (chat === undefined || message.chat === chat) this.close(message, 'left')
    if (chat === undefined) this.flush()
  }

  /** Call after every render of a chat in view. Without an open message it does nothing. */
  look(chat: string, screen: () => Screen) {
    if (!this.messages.some(message => message.chat === chat)) return
    this.screen = { chat, shown: screen() }
    this.watch()
  }

  private watch() {
    if (this.framed || !this.news(false).length) return
    this.framed = true
    let drawn: Drawn[] = []
    // Several renders can share a frame. Only the last one is ever seen.
    this.paint(() => { this.framed = false; drawn = this.news(true) }, now => {
      for (const { message, turn, news } of drawn) {
        if (!this.messages.includes(message)) continue
        for (const mark of news.now) this.keep(message, mark, turn, now - message.tapped)
        for (const mark of news.missed) this.keep(message, mark, turn, null)
        if (news.end) this.close(message, news.end)
      }
      if (drawn.some(({ news }) => news.fading)) this.watch() // A fade goes on without another render.
    })
  }

  /** What is new on the screen. Only while `drawing` a frame is it known how much of it shows. */
  private news(drawing: boolean): Drawn[] {
    if (!this.screen) return []
    const { chat, shown } = this.screen
    return this.messages.filter(message => message.chat === chat).map(message => {
      const news = this.compare(message, shown, drawing ? shown.opacity : undefined)
      return { message, turn: message.turn, news }
    }).filter(({ news }) => news.now.length || news.missed.length || news.fading || news.end)
  }

  private compare(message: Message, screen: Screen, opacity: Screen['opacity']): News {
    const { transcript, playback } = screen, following = screen.following()
    const news: News = { now: [], missed: [], fading: false }
    const show = (mark: Mark, inView: boolean, ...parts: Part[]) => {
      if (mark in message.seen || mark in message.guess) return
      const shown = opacity && inView && parts.length ? Math.max(...parts.map(part => opacity(part) ?? -1)) : 1
      if (!inView || shown < 0) news.missed.push(mark)
      else if (shown > visible) news.now.push(mark)
      else news.fading = true
    }
    if (!message.known) this.findTurn(message, transcript)
    if (!message.looked) {
      message.looked = true
      if (playback.pending && playback.pendingTurn !== message.turn) { // The last answer is still being typed out.
        if (message.kind === 'files') message.dots = false // They show at once only for text.
        message.kind = 'queued'
      }
    }
    const waiting = screen.queue.some(item => item.id === message.id)
    if (waiting || screen.pending === message.id || playback.messages.some(item => item.id === message.id)) {
      show('bubble', waiting || following, ...waiting ? [] : [{ id: message.id }]) // Only the chat itself fades in.
    }
    if (message.joined) return { ...news, end: 'joined' }

    const { turn } = message
    if (turn === undefined) {
      if (screen.sign && message.dots) {
        show('sign', following, 'sign')
        if (screen.emoji) show('emoji', following, 'sign')
      }
    } else {
      const reply = playback.messages.filter(item => item.role === 'assistant' && item.turn === turn)
      const dots = screen.sign && (transcript.activeTurn === turn || playback.pendingTurn === turn)
      if (reply.length || dots) show('sign', following, ...reply.length ? [{ turn }] : [], ...dots ? ['sign' as const] : [])
      if (dots && screen.emoji) show('emoji', following, 'sign')
      if (!('text' in message.seen) && !('text' in message.guess) &&
        reply.some(item => item.blocks.some(block => block.type === 'text' && splitReplies(block.text).text.trim()))) show('text', following, { turn })
    }
    if (screen.connecting) return { ...news, end: 'reconnected' }
    if (turn === undefined || !message.known) return news
    if (transcript.questions.some(question => question.turn === turn)) return { ...news, end: 'asked' }
    if (transcript.completedTurns?.includes(turn)) message.completed = true
    if (transcript.activeTurn === turn) return news
    if (!message.completed) return { ...news, end: 'cut' }
    if (!playback.pending || playback.pendingTurn !== undefined && playback.pendingTurn > turn) {
      // The composer shows it too, wherever the reader is.
      show('finished', true, ...following && playback.messages.some(item => item.role === 'assistant' && item.turn === turn) ? [{ turn }] : [])
      if (!news.fading) news.end = 'finished'
    }
    return news
  }

  /** Finds the turn that answers a message. Before the Host says so, the running one is a guess. */
  private findTurn(message: Message, transcript: Transcript) {
    const index = transcript.messages.findIndex(item => item.id === message.id)
    const turn = index < 0 ? transcript.activeTurn ?? message.turn : transcript.messages[index].turn
    if (turn !== message.turn) {
      if (message.turn !== undefined) message.kind = 'queued' // Another device was first.
      message.guess = {}
      message.turn = turn
    }
    if (index < 0) return
    message.known = true
    message.joined = turn !== undefined && (turn === message.before ||
      transcript.messages.slice(0, index).some(item => item.role === 'assistant' && item.turn === turn))
    if (!message.joined) message.seen = { ...message.guess, ...message.seen }
    message.guess = {}
  }

  /** `turn` is the one the mark was seen for. By the time its frame is on the
   *  screen, it can turn out to answer another message. */
  private keep(message: Message, mark: Mark, turn: number | undefined, value: number | null) {
    const own = mark === 'bubble' || turn === undefined
    if (!own && (turn !== message.turn || message.joined)) return
    if (value !== null && value < 0) value = null // The clocks disagree, so the number says nothing.
    ;(own || message.known ? message.seen : message.guess)[mark] ??= value
  }

  private close(message: Message, end: End) {
    this.messages = this.messages.filter(item => item !== message)
    if (!this.messages.length) this.screen = undefined
    const seen = marks.flatMap(mark => message.seen[mark] == null ? [] : [[mark, Math.round(message.seen[mark])]])
    if (seen.length) this.save({ kind: message.kind, end, ...Object.fromEntries(seen) })
  }
}

export type Summary = { kind: Kind; mark: Mark; count: number; median: number; slowest: number }

export function summarise(timings: Timing[]): Summary[] {
  return (['plain', 'queued', 'files'] as const).flatMap(kind => marks.flatMap(mark => {
    const values = timings.flatMap(timing => timing.kind === kind && timing[mark] !== undefined ? [timing[mark]] : []).sort((a, b) => a - b)
    if (!values.length) return []
    const middle = values.length / 2
    return [{ kind, mark, count: values.length, slowest: values.at(-1)!,
      median: Math.round((values[Math.floor(middle)] + values[Math.ceil(middle) - 1]) / 2) }]
  }))
}

/** Keeps the latest timings on this device and hands each one to `send`. */
export class TimingLog {
  private readonly store: { read(): string | null; write(text: string): void }
  private readonly send: (timing: Timing) => Promise<unknown>
  constructor(store: TimingLog['store'], send: TimingLog['send']) { this.store = store; this.send = send }
  list(): Timing[] {
    try {
      const saved = JSON.parse(this.store.read() ?? '[]')
      return Array.isArray(saved) ? saved : []
    } catch { return [] }
  }
  clear() { this.store.write('[]') }
  add(timing: Timing) {
    try { this.store.write(JSON.stringify([...this.list(), timing].slice(-200))) } catch { /* Storage can be full or off. */ }
    void this.send(timing).catch(() => {}) // Only the Host's copy is lost.
  }
}

/** Type `kamiTimings()` in the developer console to read them. */
export function readInConsole(log: TimingLog) {
  const read = () => { console.table(summarise(log.list())); return log.list() }
  Object.assign(globalThis, { kamiTimings: Object.assign(read, { clear: () => log.clear() }) })
}

/** Saves timings a second late, when the finished answer has long been drawn. */
export class Saver {
  private readonly log: TimingLog
  private readonly waiting: Timing[] = []
  private timer?: ReturnType<typeof setTimeout>
  constructor(log: TimingLog) { this.log = log }
  save(timing: Timing) {
    this.waiting.push(timing)
    clearTimeout(this.timer)
    this.timer = setTimeout(() => this.flush(), 1000)
  }
  flush() {
    clearTimeout(this.timer)
    for (const timing of this.waiting.splice(0)) this.log.add(timing)
  }
}

const nextFrame: Paint = (before, after) => {
  requestAnimationFrame(() => {
    before()
    // This task runs right after the browser has painted the frame.
    const { port1, port2 } = new MessageChannel()
    port1.onmessage = () => { port1.close(); after(performance.now()) }
    port2.postMessage(null)
  })
}

let browser: ChatTimings | undefined
let sendFromBrowser: (timing: Timing) => Promise<unknown>
/** The timings of this window, for every chat in it. */
export function browserTimings(storageKey: string, send: (timing: Timing) => Promise<unknown>) {
  sendFromBrowser = send
  if (browser) return browser
  const log = new TimingLog({ read: () => localStorage.getItem(storageKey), write: text => localStorage.setItem(storageKey, text) },
    timing => sendFromBrowser(timing))
  readInConsole(log)
  const saver = new Saver(log), timings = new ChatTimings(nextFrame, timing => saver.save(timing), () => saver.flush())
  // The page can be closed, reloaded or thrown away without another event.
  addEventListener('pagehide', () => timings.leave())
  document.addEventListener('visibilitychange', () => { if (document.hidden) timings.leave() })
  return browser = timings
}
