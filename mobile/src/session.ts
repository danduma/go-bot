import * as SecureStore from 'expo-secure-store'
import type { SignIn } from '../../frontend/src/api/controller'

/** Proof of one sign-in. It lasts until the user signs out, so the password is asked for once. */
export type Session = SignIn & { token: string }

const key = 'kami.session'

export async function loadSession(): Promise<Session | undefined> {
  try {
    const saved = JSON.parse(await SecureStore.getItemAsync(key) ?? '{}')
    return typeof saved.userId === 'string' && typeof saved.token === 'string' && typeof saved.appAccess === 'string' ? saved : undefined
  } catch { return undefined }
}
export function saveSession({ userId, token, appAccess }: Session) {
  // The app also reconnects in the background, while the phone is locked.
  return SecureStore.setItemAsync(key, JSON.stringify({ userId, token, appAccess }), { keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK })
}
export const clearSession = () => SecureStore.deleteItemAsync(key)
