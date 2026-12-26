import userPicture from '../assets/companions/headphone-fluff/original.webp'
import { useEffect, useRef, useState } from 'react'
import { FolderOpen, Goal, Layers2, LogOut, MessageCircle, Newspaper, Power, Settings2 } from 'lucide-react'
import { HarnessAvatar } from '../HarnessAvatar'
import { useLocale } from '../locale'

export type RailPage = 'chats' | 'today' | 'plans' | 'apps'
type Props = {
  userId: string; page?: RailPage; settingsOpen: boolean; chatsOpen: boolean
  ready: boolean; stopping: boolean; error: string; /** The pages where something is unread. */ unread: Partial<Record<RailPage, boolean>>
  onOpen: (page: RailPage) => void; onFiles: () => void; onSettings: () => void; onStop: () => void; onSignOut: () => void
}
const items = [
  { id: 'chats', label: 'Chats', Icon: MessageCircle },
  { id: 'today', label: 'Today', Icon: Newspaper },
  { id: 'plans', label: 'Plans', Icon: Goal },
  { id: 'apps', label: 'Apps', Icon: Layers2 },
] as const

export function NavigationRail(props: Props) {
  const { t } = useLocale()
  const [account, setAccount] = useState(false)
  const dock = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!account) return
    const outside = (event: PointerEvent) => { if (!dock.current?.contains(event.target as Node)) setAccount(false) }
    document.addEventListener('pointerdown', outside)
    return () => document.removeEventListener('pointerdown', outside)
  }, [account])
  return <nav className="navigation-rail" aria-label={t('Main navigation')}>
    <div className="rail-brand"><HarnessAvatar className="rail-logo" /></div>
    <div className="rail-links">{items.map(({ id, label, Icon }) => <button key={id} type="button" className="rail-button" onClick={() => props.onOpen(id)}
      disabled={!props.ready && id !== 'chats'} aria-describedby={props.unread[id] ? 'rail-unread-' + id : undefined}
      aria-current={props.page === id ? 'page' : undefined}
      aria-expanded={id === 'chats' ? props.chatsOpen : undefined} aria-controls={id === 'chats' ? 'chat-sidebar' : undefined}>
      <Icon size={20} strokeWidth={1.65} aria-hidden="true" /><span className="rail-label">{t(label)}</span>{props.unread[id] && <span id={'rail-unread-' + id} className="rail-unread" role="img" aria-label={t('New messages')} />}
    </button>)}</div>
    <div className="rail-bottom">
      <div className="rail-account" ref={dock} onKeyDown={event => { if (event.key === 'Escape') { setAccount(false); dock.current?.querySelector<HTMLButtonElement>('button')?.focus() } }}>
        <button id="account-menu-toggle" className="rail-avatar" type="button" aria-label={t('Account actions')} title={props.userId} aria-expanded={account} aria-current={props.settingsOpen ? 'page' : undefined} onClick={() => setAccount(value => !value)}><img src={userPicture} alt="" className="rail-account-avatar" /></button>
        {account && <div className="account-popover" role="group" aria-label={t('Account actions')}>
          <div className="rail-account-heading"><strong>{props.userId}</strong><span>{t(props.ready ? 'Personal workspace' : 'Host unavailable')}</span></div>
          <button type="button" onClick={() => { setAccount(false); props.onSettings() }}><Settings2 size={17} />{t('Settings')}</button>
          {/* The header of a phone has no room for it. */}
          <button type="button" className="rail-files" disabled={!props.ready} onClick={() => { setAccount(false); props.onFiles() }}><FolderOpen size={17} />{t('File system')}</button>
          <button type="button" onClick={props.onSignOut}><LogOut size={17} />{t('Sign out')}</button>
          <button type="button" className="stop-host" disabled={!props.ready || props.stopping} onClick={props.onStop}><Power size={17} />{t(props.stopping ? 'Stopping Host…' : 'Stop Host')}</button>
          {props.error && <p className="feedback" role="alert">{t(props.error)}</p>}
        </div>}
      </div>
    </div>
  </nav>
}
