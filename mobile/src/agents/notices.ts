import type { WaitingList, WaitingSignIn } from '../../../frontend/src/agents/waiting.ts'

/** Where a tapped notification leads. */
export type NoticeTarget = { chat: string; signIn?: undefined } | { chat?: undefined; signIn: Pick<WaitingSignIn, 'kind' | 'id'> }

export const chatNotice = (chat: string) => 'chat:' + chat
export const signInNotice = ({ kind, id }: WaitingSignIn) => 'sign-in:' + kind + ':' + id

export function noticeTarget(key?: string | null): NoticeTarget | undefined {
  const [, chat] = /^chat:(.+)$/.exec(key ?? '') ?? []
  if (chat) return { chat }
  const [, kind, id] = /^sign-in:(\w+):(.+)$/.exec(key ?? '') ?? []
  return kind ? { signIn: { kind: kind as WaitingSignIn['kind'], id } } : undefined
}

/** Reads the list again and opens what waits in this chat, if anything does. */
export function whenWaiting(list: WaitingList, chat: string, open: (request: string) => void) {
  const stop = list.subscribe(() => {
    const { items, error } = list.get()
    if (error) return // Read again when the connection is back.
    stop()
    const request = items.find(item => item.chat === chat)?.request
    if (request) open(request)
  })
  void list.refresh()
  return stop
}
