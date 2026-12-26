import type { ReactNode } from 'react'
import { Ellipsis } from 'lucide-react'
import { useLocale } from '../locale'

/** Whether a chat waits for the owner. */
export type Asks = (chat: string) => 'approval' | 'question' | null | undefined
export type OpenMenu = (anchor: HTMLElement, x: number, y: number) => void

export function UnreadMark({ count }: { count: number }) {
  const { t } = useLocale()
  return count > 0 ? <span className="unread-mark"><span aria-hidden="true">{count > 99 ? '99+' : count}</span><span className="sr-only">{t('Unread messages: {count}', { count })}</span></span> : null
}

/** One line in the list of chats. With `menu` it has a menu, also on a right click and from the keyboard. */
export function ChatRow({ id, title, icon, note, selected, asking, unread, mark, before, action, menu, onChoose }: {
  id: string; title: string; icon?: ReactNode; note?: string; selected: boolean; asking?: 'approval' | 'question' | null; unread: number
  mark?: ReactNode; before?: ReactNode; /** A button beside the menu. */ action?: ReactNode; menu?: OpenMenu; onChoose: (id: string) => void
}) {
  const { t } = useLocale()
  return <div className={'chat-row' + (selected ? ' selected' : '') + (unread ? ' is-unread' : '')} onContextMenu={menu && (event => {
    event.preventDefault()
    menu(event.currentTarget.querySelector<HTMLElement>('.chat-link')!, event.clientX, event.clientY)
  })}>
    {before}
    <button type="button" className="chat-link" aria-current={selected ? 'page' : undefined} title={title} onClick={() => onChoose(id)}
      onKeyDown={menu && (event => {
        if (event.key !== 'ContextMenu' && !(event.shiftKey && event.key === 'F10')) return
        event.preventDefault()
        const box = event.currentTarget.getBoundingClientRect()
        menu(event.currentTarget, box.left + 12, box.bottom)
      })}>
      {icon}
      <span className="chat-label">{title}
        {asking && <small className="session-attention"><span aria-hidden="true" />{t(asking === 'approval' ? 'Approval needed' : 'Answer needed')}</small>}
        {note && <small>{note}</small>}
      </span>
      <UnreadMark count={unread} />
      {mark}
    </button>
    {action}
    {menu && <button type="button" className="icon-button row-actions" aria-label={t('Actions for {name}', { name: title })} aria-haspopup="menu" onClick={event => {
      const box = event.currentTarget.getBoundingClientRect()
      menu(event.currentTarget, box.right - 190, box.bottom)
    }}><Ellipsis size={18} /></button>}
  </div>
}
