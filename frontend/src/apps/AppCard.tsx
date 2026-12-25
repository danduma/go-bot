import { useEffect, useRef, useState } from 'react'
import { BookOpen, Briefcase, ChessKnight, HeartPulse, Layers2, LayoutDashboard, Map, ShoppingCart, Wallet } from 'lucide-react'
import { appIconName } from './icons'
import type { AppPresentation } from './bridge'
import { useCachedApp, useAppCache } from './cacheContext'
import { AppDocument } from './AppDocument'
import './app-card.css'

const icons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }
export function AppCard({ app, onOpen, t }: {
  app: AppPresentation
  onOpen: (id: string) => void
  t: (key: string, values?: Record<string, string | number>) => string
}) {
  const cache = useAppCache(), entry = useCachedApp(app.id)
  const preview = useRef<HTMLSpanElement>(null)
  const [width, setWidth] = useState(288), [near, setNear] = useState(false)
  useEffect(() => {
    const node = preview.current
    if (!node) return
    const resize = new ResizeObserver(() => setWidth(node.clientWidth))
    const observer = new IntersectionObserver(([row]) => setNear(row.isIntersecting), { rootMargin: '180px' })
    resize.observe(node); observer.observe(node)
    return () => { resize.disconnect(); observer.disconnect() }
  }, [])
  const view = entry.view, title = view?.app.title ?? t('App')
  const Icon = icons[appIconName(view?.app.type)]
  return <button type="button" className="chat-app-card" onClick={() => onOpen(app.id)} aria-label={t('Open app: {title}', { title })}>
    <span ref={preview} className="chat-app-preview" aria-hidden="true" inert>
      {view?.html && near ? <span className="chat-app-document" style={{ transform: `scale(${width / 390})` }}>
        <AppDocument key={entry.generation + ":" + view.app.position} id={app.id} title={title} build={view.app.build} html={view.html} request={cache.previewRequest} look={view.presentation} readOnly />
      </span> : <span className="chat-app-placeholder"><Icon size={32} strokeWidth={1.35} />{entry.error && <span>{t('Preview unavailable')}</span>}</span>}
    </span>
    <span className="chat-app-info"><Icon size={29} strokeWidth={1.65} aria-hidden="true" /><span className="chat-app-label"><strong>{title}</strong><span>{t('App')}</span></span></span>
  </button>
}
