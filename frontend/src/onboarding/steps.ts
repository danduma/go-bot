// What a newcomer sees first, shared by the web and mobile apps: they name Kami,
// design it and choose how it talks. Then it shows what it can do, one idea per
// screen, and turns into the shape of each job.
import type { BodyId, BotState, Look } from '../bots/bits.ts'

export type StepCard = { title: string; detail?: string; from?: 'them' | 'kami' }
export type Step = {
  id: 'hello' | 'marketing' | 'customers' | 'trips' | 'research' | 'team' | 'design' | 'manner' | 'start'
  title: string; text: string; state: BotState
  /** The shape and activity Kami takes on. Its colour stays the user's. */
  as?: Pick<Look, 'body' | 'bit' | 'verb'>
  cards?: StepCard[]
}
export const steps: Step[] = [
  { id: 'hello', title: 'Hi, I’m {name}!', text: 'I’m your chief of staff. What would you like to call me?', state: 'waiting' },
  { id: 'design', title: 'How should I look?', text: 'Pick a color and a shape. You can change them anytime.', state: 'idle' },
  { id: 'manner', title: 'How should I talk to you?', text: 'Pick the one you like. You can change it anytime.', state: 'waiting' },
  { id: 'marketing', title: 'I run your marketing', text: 'Posts, newsletters and campaigns, written in your voice.', state: 'working', as: { body: 'clover', bit: 'dot', verb: 'scribble' },
    cards: [{ title: 'Launch post', detail: 'Ready for your review' }, { title: 'Newsletter', detail: 'Goes out on Tuesday' }] },
  { id: 'customers', title: 'I reply to your customers', text: 'I answer the easy ones and ask you when I’m not sure.', state: 'working', as: { body: 'bubble', bit: 'ring', verb: 'ping' },
    cards: [{ title: 'Where is my order?', from: 'them' }, { title: 'It ships today. Here’s your tracking link!', from: 'kami' }] },
  { id: 'trips', title: 'I help you book trips', text: 'Flights, hotels and a plan that fits your calendar.', state: 'working', as: { body: 'capsule', bit: 'dot', verb: 'orbit' },
    cards: [{ title: 'Flight to Lisbon', detail: 'Friday, 9:40' }, { title: 'Hotel by the river', detail: '3 nights' }] },
  { id: 'research', title: 'I look into things', text: 'I read, compare and come back with an answer and its sources.', state: 'working', as: { body: 'hex', bit: 'ring', verb: 'scan' },
    cards: [{ title: 'Competitor overview', detail: '12 sources' }, { title: 'Weekly numbers', detail: 'Summary ready' }] },
  { id: 'team', title: 'I bring a whole team', text: 'For bigger jobs I coordinate specialists, each with their own skills.', state: 'working' },
  { id: 'start', title: 'What shall we do first?', text: 'Pick one and I’ll get the conversation going.', state: 'waiting' },
]
/** Specialists on stage in the team step. */
export const crew = ['growth-lead', 'coder', 'inbox', 'video-producer', 'researcher'] as const
export const starterShapes: BodyId[] = ['square', 'capsule', 'house', 'hex', 'dome', 'bubble', 'star', 'shield', 'clover', 'flower', 'cloud', 'heart']
/** Ways to talk. `text` becomes the personality in the user's language, where they can edit it
 *  in Settings; none leaves Kami as it is. The samples all say the same thing. */
export const manners = [
  { id: 'balanced', label: 'Balanced', sample: 'Two of your meetings overlap on Tuesday. Shall I move the second one?', text: '' },
  { id: 'warm', label: 'Warm', sample: 'Tuesday looks full, and two meetings overlap. Don’t worry, I can find a better time for one of them.', text: 'Be warm, patient and encouraging. Notice how I’m doing and enjoy small wins with me, but stay honest.' },
  { id: 'direct', label: 'Direct', sample: 'Tuesday: two meetings clash. I’d move the second.', text: 'Be direct and brief. Start with the answer, skip the pleasantries, and tell me plainly when you disagree.' },
  { id: 'playful', label: 'Playful', sample: 'On Tuesday you’re in two meetings at once. Impressive! Shall I move one, or do we clone you?', text: 'Be playful and light-hearted, with a dry joke now and then. Be serious when the subject is.' },
  { id: 'formal', label: 'Formal', sample: 'Two of your meetings on Tuesday coincide. Would you like me to propose a new time for the second?', text: 'Be polite, precise and businesslike. Write full sentences, without jokes or emoji.' },
] as const
export type Manner = typeof manners[number]
export const mannerText = (manner: Manner, t: (key: string) => string) => manner.text && t(manner.text)
/** The way to talk that a personality text stands for, if the user has not written their own. */
export const mannerOf = (personality: string, t: (key: string) => string) => manners.find(manner => mannerText(manner, t) === personality.trim())
/** The prompt becomes a draft in the main chat, so the user sends it. */
export const goals = [
  { id: 'marketing', label: 'Plan my marketing', prompt: 'Help me plan my marketing for this week. Ask me what you need to know first.', body: 'clover' },
  { id: 'customers', label: 'Answer my customers', prompt: 'Help me answer my customers. Tell me how to connect my inbox and what you need to know.', body: 'bubble' },
  { id: 'trips', label: 'Plan a trip', prompt: 'Help me plan a trip. Ask me where, when and what I like.', body: 'capsule' },
  { id: 'research', label: 'Research something', prompt: 'I want you to research something for me. Ask me what it is about.', body: 'hex' },
  { id: 'chat', label: 'Just look around', prompt: '', body: 'square' },
] as const satisfies readonly { id: string; label: string; prompt: string; body: BodyId }[]
/** Kami's own purple, the same in light and dark. */
export const PAINT = { main: '#7a3cc4', edge: '#59259a', on: '#ffffff', shine: '#ffffff40' }
