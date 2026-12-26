import type { ReactNode } from 'react'
import { useLocale } from '../locale'
export function WorkspaceHeader({ title, name, start, actions }: { title: string; /** What the owner named, in place of a title of Kami's own. */ name?: string; start?: ReactNode; actions?: ReactNode }) {
  const { t } = useLocale()
  return <header className="workspace-header">
    <div className="workspace-header-start">{start ?? <span className="workspace-label" />}</div>
    <div className="workspace-breadcrumb"><strong title={name ?? t(title)}>{name ?? t(title)}</strong></div>
    <div className="workspace-header-actions">{actions}</div>
  </header>
}
