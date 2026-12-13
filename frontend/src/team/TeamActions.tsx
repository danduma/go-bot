import { useEffect, useRef, useState } from 'react'
import { Library, Plus } from 'lucide-react'

export function TeamActions({ active, onDefinitions, onCreate, t }: { active: boolean; onDefinitions: () => void; onCreate: () => void; t: (text: string) => string }) {
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => { if (!active) setOpen(false) }, [active])
  useEffect(() => {
    if (!open) return
    root.current?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus()
    const outside = (event: PointerEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { setOpen(false); trigger.current?.focus() } }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape) }
  }, [open])
  function choose(action: () => void) { setOpen(false); action() }
  return <div ref={root} className="team-actions">
    <button ref={trigger} type="button" className="icon-button" aria-label={t('Team actions')} title={t('Team actions')} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}><Plus size={19}/></button>
    {open && <div role="menu" aria-label={t('Team actions')} className="team-actions-menu" onKeyDown={event => {
      const items = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'))
      const index = items.indexOf(document.activeElement as HTMLButtonElement)
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); items[(index + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus() }
      if (event.key === 'Tab') setOpen(false)
    }}>
      <button type="button" role="menuitem" onClick={() => choose(onDefinitions)}><Library size={16}/>{t('Definitions')}</button>
      <button type="button" role="menuitem" onClick={() => choose(onCreate)}><Plus size={16}/>{t('Create team')}</button>
    </div>}
  </div>
}
