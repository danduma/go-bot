// What a newcomer sees first, shared by the web and mobile apps: they name Kami,
// design it and choose how it talks. Then it shows what it can do, one idea per
// screen, and turns into the shape of each job.
import type { BodyId, BotState, Look } from '../bots/bits.ts'

export type StepCard = { title: string; detail?: string; from?: 'them' | 'kami' }
export type Step = {
  id: 'hello' | 'topics' | 'goals' | 'memory' | 'apps' | 'team' | 'design' | 'manner' | 'start'
  title: string; text: string; state: BotState
  /** The shape and activity Kami takes on. Its colour stays the user's. */
  as?: Pick<Look, 'body' | 'bit' | 'verb'>
  cards?: StepCard[]
}
export const steps: Step[] = [
  { id: 'hello', title: 'Hi, I’m {name}!', text: 'I’m your chief of staff. What would you like to call me?', state: 'waiting' },
  { id: 'design', title: 'How should I look?', text: 'Pick a color and a shape. You can change them anytime.', state: 'idle' },
  { id: 'manner', title: 'How should I talk to you?', text: 'Pick the one you like. You can change it anytime.', state: 'waiting' },
  { id: 'topics', title: 'I keep things in topics', text: 'Each topic has its own chats, goals and tasks. A few are ready, and you can add more.', state: 'working', as: { body: 'capsule', bit: 'dot', verb: 'sort' },
    // The Host names its first topics in English in every language, so these names are not translated.
    cards: [{ title: '#Development', detail: 'Apps we build together' }, { title: '#Work', detail: 'Projects and weekly tasks' }] },
  { id: 'goals', title: 'I keep your goals moving', text: 'Give me a goal and I track its progress. Work that repeats runs on time under Tasks.', state: 'working', as: { body: 'star', bit: 'dot', verb: 'climb' },
    cards: [{ title: 'Learn Spanish', detail: 'Progress: lesson 12 of 40' }, { title: 'Monday briefing', detail: 'Every Monday at 09:00' }] },
  { id: 'memory', title: 'I remember what you like', text: 'Tell me once. You can read, edit or delete my notes in Memory.', state: 'working', as: { body: 'bubble', bit: 'dot', verb: 'scribble' },
    cards: [{ title: 'Short answers, please. And no meetings before 10.', from: 'them' }, { title: 'Noted! I’ll keep both in mind.', from: 'kami' }] },
  { id: 'apps', title: 'I build apps for you', text: 'Ask for one in #Development. Then tell me what to change, or undo it.', state: 'working', as: { body: 'hex', bit: 'dot', verb: 'stack' },
    cards: [{ title: 'Habit tracker', detail: 'Pinned to our chat' }, { title: 'Spending dashboard', detail: 'Updates every morning' }] },
  { id: 'team', title: 'I bring a whole team', text: 'Bigger jobs go to specialists, like a coder or a researcher. Follow their work right in our chat.', state: 'working' },
  { id: 'start', title: 'What shall we do first?', text: 'Pick one and I’ll get the conversation going.', state: 'waiting' },
]
/** Specialists on stage in the team step. */
export const crew = ['analyst', 'coder', 'inbox', 'writer', 'researcher'] as const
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
/** The prompt becomes a draft, so the user sends it. */
export const goals = [
  { id: 'app', label: 'Build me an app', prompt: 'Help me build a small app for myself. Ask me what it should do.', body: 'hex' },
  { id: 'goal', label: 'Set a goal', prompt: 'Help me set a goal and track it. Ask me what I want to achieve and by when.', body: 'star' },
  { id: 'topic', label: 'Make a topic', prompt: 'Help me set up a topic. Ask me what it is about and what comes next.', body: 'capsule' },
  { id: 'about', label: 'Learn my preferences', prompt: 'Learn my preferences. Ask me a few questions and remember the answers.', body: 'bubble' },
  { id: 'chat', label: 'Just look around', prompt: '', body: 'square' },
] as const satisfies readonly { id: string; label: string; prompt: string; body: BodyId }[]
const [app, goal, , about] = goals
/** A request for an app is drafted in the Development topic, any other in the main chat. */
export const asksForApp = (id?: string) => id === app.id
/** Offered under the greeting of a chat that has not begun, as drafts too. */
export const starters = [
  { id: app.id, label: app.label, prompt: app.prompt },
  { id: goal.id, label: goal.label, prompt: goal.prompt },
  { id: about.id, label: about.label, prompt: about.prompt },
] as const
/** Kami's own purple, the same in light and dark. */
export const PAINT = { main: '#7a3cc4', edge: '#59259a', on: '#ffffff', shine: '#ffffff40' }
