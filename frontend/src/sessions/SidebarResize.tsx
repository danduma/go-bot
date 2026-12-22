import { platform } from '../platform'
import { useLocale } from '../locale'
import { SidebarResizeHandle } from './SidebarResizeHandle'

export function SidebarResize({ active }: { active: boolean }) {
  const { t } = useLocale()
  return <SidebarResizeHandle active={active} label={t('Resize chat sidebar')} preferenceKey={platform.storage + '-sidebar-width'} />
}
