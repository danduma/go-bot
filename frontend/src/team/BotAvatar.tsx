import { Bit, ChiefBit } from '../bots/Bit'
import type { BotState } from '../bots/bits'
import { botLook } from '../bots/looks'

/** A member as it looks everywhere in Teams. Without a bot it is the coordinator, who is the chief of staff. */
export function BotAvatar({ bot, state, size = 40 }: { bot?: Parameters<typeof botLook>[0]; state?: BotState; size?: number }) {
  const props = { state, size, still: !state, className: 'team-bot-avatar' }
  return bot ? <Bit {...props} look={botLook(bot)} /> : <ChiefBit {...props} />
}
