import { mobileConnectChat } from '../connections/calls'
import { authorizationAPI, mcpAuthorizationAPI } from '../extensions/api'
import type { CardCalls } from '../../../frontend/src/chat/cards/useCards'
import type { TranscriptCache } from '../../../frontend/src/chat/transcriptCache'
import { ApiError, type Controller } from '../api'

export const mobileCardCalls = (api: Controller, cache: TranscriptCache, session: string): CardCalls => {
  return {
    connectionAuthorization: { api: authorizationAPI(api), mcp: mcpAuthorizationAPI(api), cache },
    connectChat: mobileConnectChat(api, session),
    onConnectionChange: listener => {
      const off = cache.subscribe('@extensions', listener), reconnect = cache.subscribe('@connection', listener)
      return () => { off(); reconnect() }
    },
    schedule: (id, signal) => api.schedule(id, signal),
    editSchedule: (seen, patch) => api.editSchedule(seen.record.id, seen.updatedAt ?? null, patch),
    runSchedule: id => api.runSchedule(id),
    onScheduleChange: listener => cache.subscribe('@schedule', listener),
    code: error => error instanceof ApiError ? error.code : undefined,
  }
}
