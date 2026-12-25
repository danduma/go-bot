import { useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { platform } from '../platform'
import { useLocale } from '../locale'
import { AppIcon } from './AppIcon'
import { useKnownApps } from './placesContext'
import './places.css'

const key = () => platform.storage + '-sidebar-apps'
function wasOpen() { try { return localStorage.getItem(key()) === 'open' } catch { return false } }

/** The account's apps in the list of chats, folded until asked for. */
export function AppsGroup({ onOpen }: { onOpen: (id: string) => void }) {
  const { t } = useLocale(), apps = useKnownApps()
  const [open, setOpen] = useState(wasOpen)
  if (!apps.length) return null
  return <section className="sidebar-apps" aria-label={t('Apps')}>
    <button type="button" className="sidebar-apps-toggle" aria-expanded={open} aria-controls="sidebar-apps-list" onClick={() => {
      setOpen(!open)
      try { localStorage.setItem(key(), open ? 'folded' : 'open') } catch { /* It folds again after a reload. */ }
    }}><ChevronRight size={14} aria-hidden="true" /><span>{t('Apps')}</span><small>{apps.length}</small></button>
    <div id="sidebar-apps-list" className="sidebar-apps-list" hidden={!open}>
      {apps.map(app => <button key={app.id} type="button" className="sidebar-app" title={app.title} onClick={() => onOpen(app.id)}>
        <AppIcon app={app} size={16} /><span>{app.title}</span>{app.tile && <small>{app.tile}</small>}
      </button>)}
    </div>
  </section>
}
