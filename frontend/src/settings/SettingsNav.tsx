import { useEffect, useRef } from 'react'
import { Bot, Brain, Cpu, Plug, SlidersHorizontal } from 'lucide-react'
import { imageGenerationSettingsEnabled } from '../features'
import { useLocale } from '../locale'
import { groupOf, settingsGroups, type SettingsPage } from './groups'

const icons: Record<string, typeof Bot> = { kami: Bot, memory: Brain, accounts: Plug, ai: Cpu, general: SlidersHorizontal }

/** The groups of the settings, and below them the pages of the open one. */
export function SettingsNav({ page, onOpen }: { page: SettingsPage; onOpen: (page: SettingsPage) => void }) {
  const { t, language } = useLocale(), groups = useRef<HTMLElement>(null), pages = useRef<HTMLElement>(null)
  const group = groupOf(page), shown = group.pages.filter(item => item.id !== 'image-generation' || imageGenerationSettingsEnabled)
  // On a narrow screen a row scrolls, and the open page stays in view.
  useEffect(() => {
    const rows = [groups.current, pages.current].filter(row => row !== null)
    const reveal = () => rows.forEach(nav => {
      const current = nav.querySelector<HTMLElement>('[aria-current]')
      if (!current) return
      const row = nav.getBoundingClientRect(), tab = current.getBoundingClientRect()
      const left = tab.left < row.left ? tab.left - row.left : tab.right > row.right ? tab.right - row.right : 0
      if (left) nav.scrollBy({ left, behavior: 'auto' })
    })
    reveal()
    const resize = new ResizeObserver(reveal)
    rows.forEach(row => resize.observe(row))
    return () => resize.disconnect()
  }, [page, language])
  return <>
    <nav ref={groups} className="settings-nav" aria-label={t('Settings')}>{settingsGroups.map(item => {
      const Icon = icons[item.id]
      return <button key={item.id} type="button" aria-current={item === group ? 'page' : undefined} onClick={() => { if (item !== group) onOpen(item.pages[0].id) }}><Icon size={16} /> {t(item.label)}</button>
    })}</nav>
    {shown.length > 1 && group.id !== 'general' && <nav ref={pages} className="settings-pages" aria-label={t(group.label)}>{shown.map(item =>
      <button key={item.id} type="button" aria-current={item.id === page ? 'page' : undefined} onClick={() => onOpen(item.id)}>{t(item.label)}</button>)}</nav>}
  </>
}
