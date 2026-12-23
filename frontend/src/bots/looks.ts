// Which bot looks like what: sensible defaults, and the user's own choice on top.
import type { Transcript } from '../chat/transcript.ts'
import type { Run } from '../team/types.ts'
import { terminal } from '../team/types.ts'
import { CAST, TEAM_COLOURS, decode, encode, makeBot, RUN_STATE, BITS, verbIds, type BodyId, type BotState, type Character, type ColourId, type TipId, type VerbId } from './bits.ts'

/** The main bot: Kami in chats, the coordinator in teams. */
export const CHIEF: Character = { id: 'chief', body: 'square', bit: 'dot', verb: 'sort', colour: 'amethyst' }
export type Chief = { look: Character; shifts: boolean }

/** Reads what a client stored on this device. Anything unreadable gives the default. */
export function readChief(saved: string | null | undefined): Chief {
  try {
    const value = JSON.parse(saved ?? '') as { look?: unknown; shifts?: unknown } | null
    return { look: { ...CHIEF, ...decode(value?.look) }, shifts: value?.shifts !== false }
  } catch { return { look: CHIEF, shifts: true } }
}
export const writeChief = ({ look, shifts }: Chief) => JSON.stringify({ look: encode(look), shifts })

type Described = { id?: string; originDefinitionId?: string; avatarId?: string; name?: string; title?: string }
/** The chosen look, else the built-in one, else one made from the job title. */
export function botLook(bot: Described): Character {
  const id = bot.id || bot.name || bot.title || 'bot'
  const chosen = decode(bot.avatarId)
  if (chosen) return { ...chosen, id }
  const builtin = [bot.originDefinitionId, bot.id].find(ref => ref?.startsWith('builtin:'))?.slice('builtin:'.length)
  if (builtin && Object.hasOwn(CAST, builtin)) { const { body, bit, verb, colour } = CAST[builtin]; return { id, body, bit, verb, colour } }
  return makeBot(bot.title ?? '', id)
}
export const defaultLook = (bot: Described) => botLook({ ...bot, avatarId: undefined })

/** Writes the look down, so a bot keeps it when it is copied or gets a new id. */
export const keepLook = <T extends Described>(bot: T): T => ({ ...bot, avatarId: encode(botLook(bot)) })

/** Two copies of one bot in a team get different colours. */
export function distinctLooks<T extends Described>(bots: T[]): T[] {
  const looks = new Set<string>(), colours = new Set<ColourId>(bots.map(bot => botLook(bot).colour))
  return bots.map(bot => {
    const look = botLook(bot)
    if (looks.has(encode(look))) look.colour = TEAM_COLOURS.find(colour => !colours.has(colour) && !looks.has(encode({ ...look, colour }))) ?? look.colour
    looks.add(encode(look)); colours.add(look.colour)
    return { ...bot, avatarId: encode(look) }
  })
}

/** What a team member is doing, from its latest attempts. */
export function botState(id: string, runs: Run[]): BotState {
  const own = runs.filter(run => run.botId === id && !run.supersededBy), active = own.filter(run => !terminal(run))
  const states = (active.length ? active : own.slice(-1)).map(run => RUN_STATE[run.status] ?? 'idle')
  return (['waiting', 'working', 'thinking', 'blocked', 'done'] as const).find(state => states.includes(state)) ?? 'idle'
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
