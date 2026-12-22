import type { ClientIdentity } from '../../../../frontend/src/clients/identity'
import { clientIdentityHeader, encodeClientIdentity } from '../../../../frontend/src/clients/identity'
import type { LoopbackReceiver } from '../../../../frontend/src/extensions/useLoopbackAuthorization'
import type { Language } from '../../../../frontend/src/i18n/languages.cjs'
import { setPlatform } from '../../../../frontend/src/platform'

export type DesktopCommand = { type: 'new-chat' | 'resume' | 'navigate'; path?: string }
export type Configuration = { controller: string; version: string; identity: ClientIdentity; language: Language }

declare global {
  interface Window {
    desktop: {
      platform: string
      oauth: LoopbackReceiver
      setLanguage(value: Language): Promise<void>
      configuration(): Promise<Configuration>
      notify(value: { sessionId: string; kind: 'approval' | 'question' | 'completed' }): Promise<boolean>
      onCommand(listener: (command: DesktopCommand) => void): () => void
    }
  }
}

// The app renders the Web interface from frontend/. Everything that differs on
// the desktop is set here, before that interface loads.
setPlatform({
  desktop: true,
  storage: 'go-bot.desktop',
  origin: () => '',
  oauth: window.desktop.oauth,
  onLanguage: language => { void window.desktop.setLanguage(language).catch(() => {}) },
  onAttention: (sessionId, kind) => { void window.desktop.notify({ sessionId, kind }).catch(() => {}) },
})
export function configure({ controller, identity }: Configuration) {
  setPlatform({ origin: () => controller, streamHeaders: () => ({ [clientIdentityHeader]: encodeClientIdentity(identity) }) })
}
