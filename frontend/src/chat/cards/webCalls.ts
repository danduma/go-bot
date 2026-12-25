import { connectionsAPI } from '../../api/connections'
import { APIError, editSchedule, readSchedule, runSchedule } from '../../api/controller'
import type { TranscriptCache } from '../transcriptCache'
import type { CardCalls } from './useCards'

export const webCardCalls = (userId: string, cache: TranscriptCache): CardCalls => ({
  schedule: (id, signal) => readSchedule(userId, id, signal),
  editSchedule: (seen, patch) => editSchedule(userId, seen, patch),
  runSchedule: id => runSchedule(userId, id),
  onScheduleChange: listener => cache.subscribe('@schedule', listener),
  connections: signal => connectionsAPI(userId).list(signal),
  code: error => error instanceof APIError ? error.message : undefined,
})
