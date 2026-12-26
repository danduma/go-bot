import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { WaitingList } from '../agents/waiting'
import type { SavedApproval } from '../chat/cards/approval'
import type { AppRow } from './bridge'
import type { AppCache } from './cache'
import { useAppCache } from './cacheContext'
import { stillAsked, type Asked } from './change'
import type { ChangeKey } from './changeText'

/** A change that waits for the owner's tap, until it is answered on any device. */
export function useAsked(list: WaitingList, answered: () => void) {
  const waiting = useSyncExternalStore(list.subscribe, list.get)
  const [asked, setAsked] = useState<Asked>()
  const done = useRef(answered); done.current = answered
  const pending = asked && stillAsked(asked, waiting) ? asked.approval : undefined
  useEffect(() => { if (asked && !pending) { setAsked(undefined); done.current() } }, [asked, pending])
  return { pending, wait: (approval: SavedApproval) => setAsked({ approval, after: list.look() }) }
}

/** Undoes the last change of an app, and says what came of it. */
export async function undoChange(cache: AppCache, app: AppRow): Promise<ChangeKey> {
  try { await cache.undo(app); return 'undone' }
  catch (error) { return ({ app_build_changed: 'undoChanged', app_nothing_to_undo: 'undoNothing' } as const)[errorCode(error)] ?? 'undoFailed' }
}
// The web names the Host's error in the message, the phone in a code.
const errorCode = (error: unknown) => ((error as { code?: string })?.code || (error as Error)?.message) as 'app_build_changed' | 'app_nothing_to_undo'

export function useUndo() {
  const cache = useAppCache(), [note, setNote] = useState<ChangeKey>(), [busy, setBusy] = useState(false), held = useRef(false)
  async function undo(app: AppRow) {
    if (held.current) return
    held.current = true; setBusy(true); setNote(undefined)
    setNote(await undoChange(cache, app))
    held.current = false; setBusy(false)
  }
  return { undo, note, busy }
}
