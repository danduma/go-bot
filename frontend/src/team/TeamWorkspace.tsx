import { useEffect, useState, type ComponentProps, type ReactNode } from 'react'
import { Teams } from './Teams'

// One instance belongs to AccountChat. Visiting another workspace hides this
// surface without disposing conversation, draft or definition-editor state.
export function TeamWorkspace({ active, blocked, header, ...props }: ComponentProps<typeof Teams> & { active: boolean; blocked?: boolean; header: ReactNode }) {
  const [visited, setVisited] = useState(active)
  useEffect(() => { if (active) setVisited(true) }, [active])
  if (!active && !visited) return null
  return <main className="model-settings teams-workspace-panel" data-team-workspace hidden={!active} style={active ? undefined : { display: 'none' }} aria-hidden={!active} inert={!active || blocked}>
    {header}
    <Teams {...props} active={active} />
  </main>
}
