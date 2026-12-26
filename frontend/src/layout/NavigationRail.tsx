import userPicture from '../assets/companions/headphone-fluff/original.webp'
import { useEffect, useRef, useState } from 'react'
import { Brain, CalendarClock, FolderOpen, Goal, Images, Layers2, Lightbulb, LogOut, MessageCircle, Newspaper, Power, Puzzle, Settings2 } from 'lucide-react'
import { HarnessAvatar } from '../HarnessAvatar'
import type { BoardPage } from '../board/board'
import { LanguagePicker, useLocale } from '../locale'

type Props = {
  userId: string; section: 'apps' | 'chats' | 'tasks' | 'plugins' | 'settings' | 'board' | 'memory'; page?: BoardPage; chatsOpen: boolean; filesOpen: boolean
  ready: boolean; stopping: boolean; error: string; unread: boolean
  onBoard: (page: BoardPage) => void; onApps: () => void; onChats: () => void; onTasks: () => void; onMemory: () => void; onPlugins: () => void; onFiles: () => void; onSettings: () => void
  onStop: () => void; onSignOut: () => void
}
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
  const items = [
    { id: 'chats', label: 'Chats', Icon: MessageCircle, run: props.onChats },
    { id: 'feed', label: 'Feed', Icon: Newspaper, run: () => props.onBoard('feed') },
    { id: 'ideas', label: 'Ideas', Icon: Lightbulb, run: () => props.onBoard('ideas') },
    { id: 'goals', label: 'Goals', Icon: Goal, run: () => props.onBoard('goals') },
    { id: 'library', label: 'Library', Icon: Images, run: () => props.onBoard('library') },
    { id: 'apps', label: 'Apps', Icon: Layers2, run: props.onApps },
    { id: 'tasks', label: 'Tasks', Icon: CalendarClock, run: props.onTasks },
    { id: 'memory', label: 'Memory', Icon: Brain, run: props.onMemory },
    { id: 'plugins', label: 'Plugin market', Icon: Puzzle, run: props.onPlugins },
    { id: 'files', label: 'File system', Icon: FolderOpen, run: props.onFiles },
  ] as const
  // A phone has room for the main pages; the rest move into the account menu.
  const minor = (id: string) => ['library', 'apps', 'tasks', 'memory', 'plugins', 'files'].includes(id)
  const unavailable = (id: string) => !props.ready && id !== 'chats' && id !== 'plugins'
  return <nav className="navigation-rail" aria-label={t('Main navigation')}>
    <button className="rail-brand" type="button" aria-label={t('Open chats')} title="Kami" onClick={props.onChats}><HarnessAvatar className="rail-logo" /></button>
    <div className="rail-links">{items.map(({ id, label, Icon, run }) => <button key={id} type="button" className={'rail-button' + (minor(id) ? ' rail-minor' : '')} onClick={run}
      disabled={unavailable(id)} aria-label={t(label)} title={t(label)} aria-describedby={id === 'chats' && props.unread ? 'rail-unread' : undefined}
      aria-current={id !== 'files' && (props.section === id || props.page === id) ? 'page' : undefined}
      aria-expanded={id === 'chats' ? props.chatsOpen : id === 'files' ? props.filesOpen : undefined}
      aria-controls={id === 'chats' ? 'chat-sidebar' : id === 'files' ? 'host-files' : undefined}>
      <Icon size={20} strokeWidth={1.65} /><span className="rail-tooltip">{t(label)}</span>{id === 'chats' && props.unread && <span id="rail-unread" className="rail-unread" role="img" aria-label={t('New messages')} />}
    </button>)}</div>
    <div className="rail-bottom">
      <button type="button" className="rail-button rail-minor" aria-label={t('Settings')} title={t('Settings')} aria-current={props.section === 'settings' ? 'page' : undefined} onClick={props.onSettings}><Settings2 size={20} strokeWidth={1.65} /><span className="rail-tooltip">{t('Settings')}</span></button>
      <div className="rail-account" ref={dock} onKeyDown={event => { if (event.key === 'Escape') { setAccount(false); dock.current?.querySelector<HTMLButtonElement>('button')?.focus() } }}>
        <button id="account-menu-toggle" className="rail-avatar" type="button" aria-label={t('Account actions')} title={props.userId} aria-expanded={account} onClick={() => setAccount(value => !value)}><img src={userPicture} alt="" className="rail-account-avatar" /></button>
        {account && <div className="account-popover" role="group" aria-label={t('Account actions')}>
          <div className="rail-account-heading"><strong>{props.userId}</strong><span>{t(props.ready ? 'Personal workspace' : 'Host unavailable')}</span></div>
          <div className="rail-more">{items.filter(({ id }) => minor(id)).map(({ id, label, Icon, run }) => <button key={id} type="button" disabled={unavailable(id)} onClick={() => { setAccount(false); run() }}><Icon size={17} />{t(label)}</button>)}</div>
          <button type="button" onClick={() => { setAccount(false); props.onSettings() }}><Settings2 size={17} />{t('Settings')}</button>
          <div className="account-language"><LanguagePicker /></div>
          <button type="button" onClick={props.onSignOut}><LogOut size={17} />{t('Sign out')}</button>
          <button type="button" className="stop-host" disabled={!props.ready || props.stopping} onClick={props.onStop}><Power size={17} />{t(props.stopping ? 'Stopping Host…' : 'Stop Host')}</button>
          {props.error && <p className="feedback" role="alert">{t(props.error)}</p>}
        </div>}
      </div>
    </div>
  </nav>
}
