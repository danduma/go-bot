import { BookOpen, Briefcase, ChessKnight, HeartPulse, Layers2, LayoutDashboard, Map, ShoppingCart, Wallet } from 'lucide-react-native'
import { appIconName } from '../../frontend/src/apps/icons'

const icons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }

export const appIcon = (type?: string) => icons[appIconName(type)]
