import { connectChatCalls } from '../../connections/connectChat'
import { authorizationAPI, mcpAuthorizationAPI } from '../../api/extensions'
import { APIError, request, editSchedule, readSchedule, runSchedule } from '../../api/controller'
import type { TranscriptCache } from '../transcriptCache'
import type { CardCalls } from './useCards'

export const webCardCalls = (userId: string, cache: TranscriptCache, session: string): CardCalls => {
  const flows = new Map<string, ReturnType<typeof connectChatCalls>>()
  return {
    connectionAuthorization: { api: authorizationAPI(userId), mcp: mcpAuthorizationAPI(userId), cache },
    connectChat: callId => {
      let flow = flows.get(callId)
      if (!flow) { flow = connectChatCalls((path, options) => request(path, options, userId), session, callId); flows.set(callId, flow) }
      return flow
    },
    onConnectionChange: listener => {
      const off = cache.subscribe('@extensions', listener), reconnect = cache.subscribe('@connection', listener)
      return () => { off(); reconnect() }
    },
    schedule: (id, signal) => readSchedule(userId, id, signal),
    editSchedule: (seen, patch) => editSchedule(userId, seen, patch),
    runSchedule: id => runSchedule(userId, id),
    onScheduleChange: listener => cache.subscribe('@schedule', listener),
    code: error => error instanceof APIError ? error.message : undefined,
  }
}
