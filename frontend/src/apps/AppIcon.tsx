import type { CSSProperties } from 'react'
import { BookOpen, Briefcase, ChessKnight, HeartPulse, Layers2, LayoutDashboard, Map, ShoppingCart, Wallet } from 'lucide-react'
import type { AppRow } from './bridge'
import { appIconName } from './icons'

const icons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }

export function AppIcon({ app, size = 19 }: { app: Pick<AppRow, 'type' | 'presentation'>; size?: number }) {
  const Icon = icons[appIconName(app.type)], accent = app.presentation?.accent
  return <span className="app-icon" aria-hidden="true" style={accent ? { '--app-tint': accent } as CSSProperties : undefined}><Icon size={size} strokeWidth={1.65} /></span>
}
