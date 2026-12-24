import { platform } from './platform.ts'
import type { SignIn } from './api/controller.ts'

/** The account this device is signed in to. The session itself is an HttpOnly cookie. */
export type SavedAccount = SignIn & {
  /** The Host was stopped here, so a reload must not start it again. */
  paused?: boolean
}

const key = () => platform.storage + '-account'
const accountName = /^[a-z0-9][a-z0-9_-]{0,63}$/

export function savedAccount(): SavedAccount | undefined {
  try {
    const { userId, appAccess, paused } = JSON.parse(localStorage.getItem(key()) ?? '{}')
    if (!accountName.test(userId) || typeof appAccess !== 'string') return undefined
    return { userId, appAccess, ...(paused === true && { paused }) }
  } catch { return undefined }
}

export function saveAccount(account?: SavedAccount) {
  try {
    if (account) localStorage.setItem(key(), JSON.stringify(account))
    else localStorage.removeItem(key())
  } catch { /* The account stays open for this window. */ }
}
