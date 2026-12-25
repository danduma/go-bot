import { connectionCalls } from '../../../frontend/src/api/connectionCalls'
import type { CardCalls } from '../../../frontend/src/chat/cards/useCards'
import type { TranscriptCache } from '../../../frontend/src/chat/transcriptCache'
import { ApiError, type Controller } from '../api'

export const mobileCardCalls = (api: Controller, cache: TranscriptCache): CardCalls => ({
  schedule: (id, signal) => api.schedule(id, signal),
  editSchedule: (seen, patch) => api.editSchedule(seen.record.id, seen.updatedAt ?? null, patch),
  runSchedule: id => api.runSchedule(id),
  onScheduleChange: listener => cache.subscribe('@schedule', listener),
  connections: signal => connectionCalls((path, options) => api.request(path, options)).list(signal),
  code: error => error instanceof ApiError ? error.code : undefined,
})
