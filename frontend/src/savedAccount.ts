import { platform } from './platform.ts'

const key = () => platform.storage + '-account'
const accountName = /^[a-z0-9][a-z0-9_-]{0,63}$/

export function savedAccount(): string | undefined {
  try {
    const name = localStorage.getItem(key())
    return name && accountName.test(name) ? name : undefined
  } catch { return undefined }
}

export function saveAccount(name?: string) {
  try {
    if (name) localStorage.setItem(key(), name)
    else localStorage.removeItem(key())
  } catch { /* The account stays open for this window. */ }
}
