import { ChiefBit } from './bots/Bit'
import type { BotState } from './bots/bits'

/** The main bot. It rests unless it is given something to do. */
export function HarnessAvatar({ className, state, size, shifts }: { className: string; state?: BotState; size?: number; /** For the main chat, where it takes other shapes while it works. */ shifts?: boolean }) {
  return <ChiefBit className={className} state={state} size={size ?? 36} still={!state} shifts={shifts} />
}
