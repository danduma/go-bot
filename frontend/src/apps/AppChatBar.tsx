import { ArrowUpRight } from 'lucide-react'
import { useLocale } from '../locale'
import { UndoChange } from './AppHistory'
import { AppIcon } from './AppIcon'
import type { AppRow } from './bridge'
import { changeText } from './changeText'
import './change.css'

/** Stands in an app's own chat: the app, and Undo of its last change. Over the running app `onOpen` is left out. */
export function AppChatBar({ app, onOpen }: { app: AppRow; onOpen?: (id: string) => void }) {
  const { language } = useLocale()
  return <div className="app-chat-bar">
    <AppIcon app={app} size={16} /><strong title={app.title}>{app.title}</strong>
    <UndoChange key={app.id} app={app} />
    {onOpen && <button type="button" onClick={() => onOpen(app.id)}><ArrowUpRight size={16} />{changeText(language, 'open')}</button>}
  </div>
}
