import { connectChatCalls } from '../../../frontend/src/connections/connectChat.ts'
import type { Controller } from '../api'

/** Use the phone's signed-in transport; never store credentials or a resume token. */
export function mobileConnectChat(api: Pick<Controller, 'request'>, session: string) {
  const flows = new Map<string, ReturnType<typeof connectChatCalls>>()
  return (callId: string) => {
    let flow = flows.get(callId)
    if (!flow) {
      flow = connectChatCalls((path, options) => api.request(path, options), session, callId)
      flows.set(callId, flow)
    }
    return flow
  }
}
