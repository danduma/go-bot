import { requireNativeModule, requireNativeView } from 'expo'
import type { Ref } from 'react'
import type { StyleProp, ViewStyle } from 'react-native'

/**
 * Which app is speaking, and which start of it. `start` is a new number each time a page loads: after
 * `reload`, a crash, a new build or a link to another page of the app. Drop an event whose `appId` or
 * `start` is not the one you are working with. An app that never started has the number 0.
 */
export type AppStart = { appId: string; start: number }

export type AppViewHandle = {
  /**
   * Gives text to the page's `kamiNative.onmessage`. Take `appId` and `start` from the event you answer,
   * or from the last `onReady`. If that page is gone, or the app is paused, nobody gets the text and this is false.
   */
  postMessage(appId: string, start: number, text: string): Promise<boolean>
  /** Goes back inside the app. False if the app is at its first screen. */
  goBack(): Promise<boolean>
  /** Starts the app again, also after it stopped. */
  reload(): Promise<void>
}

type Event<T = {}> = { nativeEvent: AppStart & T }

export type AppViewProps = {
  ref?: Ref<AppViewHandle>
  style?: StyleProp<ViewStyle>
  /** The app's UUID in lower case, not all zeros. What the page stores belongs to this ID and survives new builds. */
  appId: string
  /** The build to show, as a path or a file:// address, with an index.html in it. A new folder restarts the app. */
  folder: string
  /** Outside addresses the app may get data from, such as `https://api.example.com`. Only https and wss. */
  allowed: string[]
  /**
   * iPhone only: opens the app in Apple's Lockdown Mode, which closes the one known way around `allowed` there.
   * WebAssembly, WebGL, IndexedDB, Web Audio and more are missing in it. A change restarts the app.
   */
  lockdown: boolean
  /**
   * For an app that is open but not on the screen. Sound and video stop. Scripts stop too, except on iOS 16 and,
   * while another app is still running, on Android; there they slow down. What the page still sends, such as a
   * last save, arrives. Nothing can be sent to it.
   */
  paused: boolean
  /** Runs in the page before the app's own code, in a function of its own. A change is used at the next start and does not restart the app. */
  startScript: string
  /** A page starts, with this new number. What is sent before the app has set `kamiNative.onmessage` is lost, so let the app speak first. */
  onReady?(event: Event): void
  /**
   * Text the page sent with `kamiNative.postMessage`, never empty. The app wrote it: check it before use.
   * In the page that call returns true if the message has gone. It returns false for a message over 3 MB, and above
   * 20,000 messages or 32 MB at once, or for long 1,000 messages or 8 MB a second; that message is not kept,
   * and the page can send it again a little later.
   */
  onMessage?(event: Event<{ data: string }>): void
  /**
   * Something the app tried and may not do. `navigation` is any link or script that leads out of the app. The app chose
   * `url`, which can have any scheme: open only https, and only after asking the person. It is empty for a `message`,
   * which was over 3 MB, and for an address over 8 KB.
   */
  onRefused?(event: Event<{ what: 'navigation' | 'download' | 'message'; url: string }>): void
  onCanGoBack?(event: Event<{ canGoBack: boolean }>): void
  /**
   * The app is not running. `missing`: no such folder or no index.html. `invalid`: a bad ID or address.
   * `crashed`: it used too much memory, for example. `flood`: it went on sending long after its messages were
   * refused. `unsupported`: Android's WebView needs an update.
   * `closedKami`: last time Kami ended while the person had this app in front of them, not paused. The app may have
   * done it, or it was only there: a fault in Kami, an update from the store or an empty battery look the same. Only
   * `reload` opens it then, so say what happened without blaming it, and let the person choose.
   * `unprotected`: iOS could not set up the limits on what the app may reach, as on a full phone, so it was not opened.
   */
  onStopped?(event: Event<{ reason: 'missing' | 'invalid' | 'crashed' | 'flood' | 'unsupported' | 'unprotected' | 'closedKami' }>): void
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
