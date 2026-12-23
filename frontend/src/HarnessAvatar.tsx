import { ChiefBit } from './bots/Bit'
import type { BotState } from './bots/bits'

/** The main bot. It rests unless it is given something to do. */
export function HarnessAvatar({ className, state, size }: { className: string; state?: BotState; size?: number }) {
  return <ChiefBit className={className} state={state} size={size ?? 36} still={!state} />
}
