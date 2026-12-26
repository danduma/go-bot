// How Kami looks: a sensible default, and the user's own choice on top.
import type { Transcript } from '../chat/transcript.ts'
import { decode, encode, makeBot, BITS, verbIds, type BodyId, type BotState, type Character, type ColourId, type TipId, type VerbId } from './bits.ts'

/** The main bot: Kami itself. */
export const CHIEF: Character = { id: 'chief', body: 'square', bit: 'dot', verb: 'sort', colour: 'amethyst' }
/** `name` is what the user calls it; empty means Kami. The app itself is always Kami. */
export type Chief = { look: Character; shifts: boolean; name: string }
export const calledName = (name: string) => name || 'Kami'
/** The same name the server would store: one line, at most 40 characters. */
export function tidyName(text: string) {
  const name = [...text.replace(/[\s\p{Cc}]+/gu, ' ').trim()].slice(0, 40).join('').trim()
  return name === 'Kami' ? '' : name
}

/** Reads what a client stored on this device. Anything unreadable gives the default. */
export function readChief(saved: string | null | undefined): Chief {
  try {
    const value = JSON.parse(saved ?? '') as { look?: unknown; shifts?: unknown; name?: unknown } | null
    return { look: { ...CHIEF, ...decode(value?.look) }, shifts: value?.shifts !== false, name: typeof value?.name === 'string' ? tidyName(value.name) : '' }
  } catch { return { look: CHIEF, shifts: true, name: '' } }
}

export function hasReply(state: Transcript, turn = state.activeTurn) {
  if (turn === null) return false
  return state.messages.some(message => message.role === 'assistant' && message.turn === turn &&
    message.blocks.some(block => block.type !== 'text' || block.text.length > 0)) ||
    (state.draft?.turn === turn && Object.values(state.draft.texts).some(text => text.length > 0))
}
/** `received` keeps a turn working through retries and gaps between steps. */
export function chiefState(state: Transcript, pending = false, received = false): BotState {
  if (state.activeTurn === null) return pending ? 'thinking' : 'idle'
  if (state.questions.length) return 'waiting'
  return received || hasReply(state) ? 'working' : 'thinking'
}

export const stateNames: Record<BotState, string> = { idle: 'Idle', thinking: 'Thinking', working: 'Working', waiting: 'Waiting for input', blocked: 'Blocked', done: 'Done' }
export const bodyNames: Record<BodyId, string> = {
  square: 'Square', block: 'Rounded square', slab: 'Slab', tower: 'Tower', trap: 'Trapezoid', house: 'House', step: 'Step',
  peak: 'Peak', gem: 'Gem', hex: 'Hexagon', pent: 'Pentagon', dome: 'Dome', slant: 'Slanted block',
  page: 'Folded page', bubble: 'Speech bubble', ribbon: 'Ribbon', tag: 'Tag', leaf: 'Leaf', spark: 'Spark', play: 'Triangle', star: 'Star', shield: 'Shield',
  clover: 'Clover', burst: 'Burst', flower: 'Flower', cloud: 'Cloud', heart: 'Heart',
  toast: 'Toast', plus: 'Cross', arch: 'Arch', pot: 'Flowerpot', cushion: 'Cushion', capsule: 'Capsule',
}
export const colourNames: Record<ColourId, string> = {
  amethyst: 'Amethyst', coral: 'Coral', tangerine: 'Tangerine', butter: 'Butter yellow', lime: 'Lime', mint: 'Mint', teal: 'Teal', sky: 'Sky blue', iris: 'Iris', orchid: 'Orchid', rose: 'Rose', stone: 'Stone',
}
export const bodyIds = Object.keys(bodyNames) as BodyId[]
export const colourIds = Object.keys(colourNames) as ColourId[]
export const tipNames: Record<TipId, string> = { dot: 'Dot', ring: 'Ring', leaf: 'Leaf' }
export const tipIds = Object.keys(BITS) as TipId[]
export const verbNames: Record<VerbId, string> = {
  type: 'Typing', stack: 'Stacking', scan: 'Inspecting', orbit: 'Orbiting', scribble: 'Scribbling', bounce: 'Bouncing', swing: 'Swinging', snip: 'Snipping',
  ping: 'Broadcasting', sort: 'Directing', grow: 'Growing', climb: 'Climbing', stamp: 'Stamping', turn: 'Circling', toss: 'Juggling', peek: 'Peeking',
}
export { verbIds }
/** Another look at random, never the one on screen. */
export function surprise(look: Character, random: () => number = Math.random): Character {
  const pick = <T,>(list: readonly T[], except?: T) => { const rest = list.filter(item => item !== except); return rest[Math.floor(random() * rest.length)] }
  return { ...look, body: pick(bodyIds, look.body), colour: pick(colourIds, look.colour), bit: pick(tipIds), verb: pick(verbIds) }
}

/** The bots of one task, its orchestrator first. Their colours differ while there are enough,
 *  and none has that of the owner's Kami. Those that join later change no earlier one. */
export function teamLooks(members: readonly { id: string; job: string }[], kami: ColourId): Character[] {
  const taken: ColourId[] = []
  return members.map(({ id, job }) => {
    const look = makeBot(job, id), start = colourIds.indexOf(look.colour)
    const inTurn = [...colourIds.slice(start), ...colourIds.slice(0, start)].filter(colour => colour !== kami)
    const colour = inTurn.find(colour => !taken.includes(colour)) ?? inTurn[0]
    taken.push(colour)
    return { ...look, colour }
  })
}
