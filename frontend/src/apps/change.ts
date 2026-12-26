import type { SavedApproval } from '../chat/cards/approval.ts'
import type { WaitingItem } from '../agents/waiting.ts'
import { appPath, type AppRequest, type AppRow } from './bridge.ts'

/** A build that the Host still has, with its source and a copy of the records from `recordsAt`. */
export type KeptBuild = { id: string; publishedAt: string; recordsAt: string; live?: boolean; undoneAt?: string }

const naming = (build: string): RequestInit => ({ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ build }) })

export async function keptBuilds(request: AppRequest, id: string) {
  return (await request<{ builds: KeptBuild[] }>(appPath(id) + '/builds')).builds
}
export const undoBuild = (request: AppRequest, id: string, build: string) => request<AppRow>(appPath(id) + '/undo', naming(build))
/** Replacing the records always waits for the owner's tap, so this gives the request that waits. */
export async function restoreRecords(request: AppRequest, id: string, build: string) {
  return (await request<{ approval: SavedApproval }>(appPath(id) + '/records/restore', naming(build))).approval
}

/** What the owner has to allow first, and the read of the waiting list from which on it must be there. */
export type Asked = { approval: SavedApproval; after: number }
/** A list that is older than the request, or could not be read, says nothing about an answer. */
export function stillAsked(asked: Asked, list: { items: WaitingItem[]; error: boolean; read: number }) {
  return list.error || list.read < asked.after || list.items.some(item => item.key === 'approval/' + asked.approval.id)
}
