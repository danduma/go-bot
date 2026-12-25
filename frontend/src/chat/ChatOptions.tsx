import { useEffect, useRef, type ReactNode } from 'react'
import { SlidersHorizontal } from 'lucide-react'
import { useLocale } from '../locale'

/** The settings of one chat. They stay mounted while closed, so a change that is being saved goes on. */
export function ChatOptions({ open, setOpen, children }: { open: boolean; setOpen: (open: boolean) => void; children: ReactNode }) {
  const { t } = useLocale()
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!open) return
    const outside = (event: PointerEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    document.addEventListener('pointerdown', outside)
    return () => document.removeEventListener('pointerdown', outside)
  }, [open, setOpen])
  return <div className="chat-options" ref={root} onKeyDown={event => {
    // The first Escape closes an open picker, which handles the key itself.
    if (event.key === 'Escape' && open && !event.defaultPrevented) { setOpen(false); trigger.current?.focus() }
  }}>
    <button ref={trigger} type="button" className="icon-button" aria-label={t('Chat options')} title={t('Chat options')} aria-expanded={open} onClick={() => setOpen(!open)}><SlidersHorizontal size={18} /></button>
    <div className="chat-options-panel" hidden={!open}>{children}</div>
  </div>
}
