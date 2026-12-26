import { CalendarClock, Goal } from 'lucide-react'
import { useLocale } from '../locale'

/** The two halves of Plans: what the owner wants, and what runs on a schedule. */
export function PlansTabs({ value, onChange }: { value: 'goals' | 'tasks'; onChange: (value: 'goals' | 'tasks') => void }) {
  const { t } = useLocale()
  return <nav className="settings-nav plans-tabs" aria-label={t('Plans')}>
    <button type="button" aria-current={value === 'goals' ? 'page' : undefined} onClick={() => onChange('goals')}><Goal size={16} /> {t('Goals')}</button>
    <button type="button" aria-current={value === 'tasks' ? 'page' : undefined} onClick={() => onChange('tasks')}><CalendarClock size={16} /> {t('Scheduled tasks')}</button>
  </nav>
}
