import { useLocale } from '../locale'
import { SidebarResizeHandle } from '../../../../frontend/src/sessions/SidebarResizeHandle'

export function SidebarResize({ active }: { active: boolean }) {
  const { t } = useLocale()
  return <SidebarResizeHandle active={active} label={t('Resize chat sidebar')} preferenceKey="go-bot.desktop-sidebar-width" />
}
