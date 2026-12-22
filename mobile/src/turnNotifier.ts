import { AppRegistry, PermissionsAndroid, Platform } from 'react-native'
import { requireOptionalNativeModule } from 'expo-modules-core'
import type { BackgroundWork, TurnNotifier } from './backgroundWork'

export const turnNotifier = requireOptionalNativeModule<TurnNotifier>('GoBotTurnNotifier') ?? undefined

let current: BackgroundWork | undefined
export function trackBackgroundWork(work?: BackgroundWork) { current = work }
/** Reports a message on its way, so its reply is announced if the app closes first. */
export function trackSend(session: string) { return current?.sending(session) ?? (() => {}) }
export function touchTeam(id: string) { current?.touch(id) }
if (turnNotifier) AppRegistry.registerHeadlessTask('GoBotBackgroundWork', () => async () => { await current?.finished() })

let asked = false
export async function askForNotifications() {
  if (asked || !turnNotifier || Platform.OS !== 'android' || Number(Platform.Version) < 33) return
  asked = true
  await PermissionsAndroid.request(PermissionsAndroid.PERMISSIONS.POST_NOTIFICATIONS).catch(() => {})
}
