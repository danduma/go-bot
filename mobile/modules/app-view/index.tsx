import { requireNativeModule, requireNativeView } from 'expo'
import type { Ref } from 'react'
import type { StyleProp, ViewStyle } from 'react-native'

export type AppViewHandle = {
  /** Gives text to the page's `kamiNative.onmessage`. False if no page is there to hear it. */
  postMessage(text: string): Promise<boolean>
  /** Goes back inside the app. False if the app is at its first screen. */
  goBack(): Promise<boolean>
  /** Starts the app again, also after it stopped. */
  reload(): Promise<void>
}

export type AppViewProps = {
  ref?: Ref<AppViewHandle>
  style?: StyleProp<ViewStyle>
  /** The app's UUID in lower case. What the page stores belongs to this ID and survives new builds. */
  appId: string
  /** The build to show, as a path or a file:// address, with an index.html in it. A new folder restarts the app. */
  folder: string
  /** Outside addresses the app may get data from, such as `https://api.example.com`. Only https and wss. */
  allowed: string[]
  /** Runs in the page before the app's own code. A change is used at the next start and does not restart the app. */
  startScript: string
  /** Text the page sent with `kamiNative.postMessage`. The app wrote it: check it before use. */
  onMessage?(event: { nativeEvent: { data: string } }): void
  /** Something the app tried and may not do. For a link, ask the person before opening `url`: the app chose it. */
  onRefused?(event: { nativeEvent: { what: 'navigation' | 'popup' | 'download' | 'message'; url: string } }): void
  onCanGoBack?(event: { nativeEvent: { canGoBack: boolean } }): void
  /**
   * The app is not running. `missing`: no such folder or no index.html. `invalid`: a bad ID or address.
   * `crashed`: it used too much memory, for example. `unsupported`: Android's WebView needs an update.
   */
  onStopped?(event: { nativeEvent: { reason: 'missing' | 'invalid' | 'crashed' | 'unsupported' } }): void
}

/** Shows one app from its folder on the phone. Nothing is fetched except from `allowed`. */
export const AppView = requireNativeView<AppViewProps>('KamiAppView')

/**
 * Deletes what the app's page stored on this phone: localStorage, IndexedDB and files.
 * Rejects while the app is open. On iOS also for a moment after it closes, and always on iOS 16.
 * On Android it rejects until Kami has been restarted, if the app was opened since Kami started.
 * So remember the ID and try again when Kami next starts.
 */
export function deleteAppData(appId: string): Promise<void> {
  return requireNativeModule<{ deleteData(appId: string): Promise<void> }>('KamiAppView').deleteData(appId)
}
