import type { AppRow } from './bridge'
import { AppIcon } from './AppIcon'
import { placeText } from './placeText'
import { useLocale } from '../locale'
import './places.css'

/** The pinned apps above a chat, each with its live line. They fold away while reading back. */
export function PinnedApps({ apps, folded, onOpen }: { apps: AppRow[]; folded: boolean; onOpen: (id: string) => void }) {
  const { language } = useLocale()
  return <nav className={'pinned-apps' + (folded ? ' is-folded' : '')} aria-label={placeText(language, 'pinned')} inert={folded}>
    {apps.map(app => <button key={app.id} type="button" className="pinned-app" title={app.tile ? app.title + '\n' + app.tile : app.title} onClick={() => onOpen(app.id)}>
      <AppIcon app={app} size={18} />
      <span><strong>{app.title}</strong>{app.tile && <small>{app.tile}</small>}</span>
    </button>)}
  </nav>
}
