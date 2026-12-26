import { useState } from 'react'
import { ChevronRight, MessageCircle } from 'lucide-react'
import { platform } from '../platform'
import { useLocale } from '../locale'
import { AppIcon } from './AppIcon'
import { useKnownApps } from './placesContext'
import { changeText } from './changeText'
import { UnreadMark } from '../topics/ChatRow'
import './places.css'
import './change.css'

const key = () => platform.storage + '-sidebar-apps'
function wasOpen() { try { return localStorage.getItem(key()) === 'open' } catch { return false } }

/** The account's apps and their chats in the list of chats, folded until asked for. */
export function AppsGroup({ selected, asks, unread, onOpen, onChat }: { selected?: string; unread: (chat: string) => number; asks: (chat: string) => 'approval' | 'question' | null | undefined; onOpen: (id: string) => void; onChat: (chat: string) => void }) {
  const { t, language } = useLocale(), apps = useKnownApps()
  const [open, setOpen] = useState(wasOpen)
  if (!apps.length) return null
  return <section className="sidebar-apps" aria-label={t('Apps')}>
    <button type="button" className="sidebar-apps-toggle" aria-expanded={open} aria-controls="sidebar-apps-list" onClick={() => {
      setOpen(!open)
      try { localStorage.setItem(key(), open ? 'folded' : 'open') } catch { /* It folds again after a reload. */ }
    }}><ChevronRight size={14} aria-hidden="true" /><span>{t('Apps')}</span>{!open && <UnreadMark count={apps.reduce((sum, app) => sum + (app.chat ? unread(app.chat) : 0), 0)} />}<small>{apps.length}</small></button>
    <div id="sidebar-apps-list" className="sidebar-apps-list" hidden={!open}>
      {apps.map(app => <div key={app.id} className="sidebar-app-row"><button type="button" className="sidebar-app" title={app.title} onClick={() => onOpen(app.id)}>
        <AppIcon app={app} size={16} /><span>{app.title}</span>{app.tile && <small>{app.tile}</small>}
      </button>{app.chat && <button type="button" className="icon-button" aria-current={app.chat === selected ? 'page' : undefined} title={changeText(language, 'chat')}
        aria-label={[changeText(language, 'chatOf', app.title), asks(app.chat) && t(asks(app.chat) === 'approval' ? 'Approval needed' : 'Answer needed'), unread(app.chat) > 0 && t('Unread messages: {count}', { count: unread(app.chat) })].filter(Boolean).join(', ')} onClick={() => onChat(app.chat!)}><MessageCircle size={16} />{(asks(app.chat) || unread(app.chat) > 0) && <span className="sidebar-app-asks" />}</button>}</div>)}
    </div>
  </section>
}
