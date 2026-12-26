import { AppWindow, Goal, Mail, MessageCircleHeart } from 'lucide-react'
import { useLocale } from '../locale'
import { asksForApp, starters } from '../onboarding/steps'
import './first-actions.css'

const icons = { app: AppWindow, goal: Goal, about: MessageCircleHeart }

/** What a newcomer can do first, under the greeting. Mail opens its own page, so it needs no
 *  model. The others become a draft that the user sends: for an app in the Development topic,
 *  otherwise here. */
export function FirstActions({ onMail, onApp, onDraft }: { onMail: () => void; onApp: (prompt: string) => void; onDraft: (prompt: string, others: string[]) => void }) {
  const { t } = useLocale()
  return <div className="first-actions" role="group" aria-label={t('What shall we do first?')}>
    <button type="button" className="first-primary" onClick={onMail}><Mail size={18} aria-hidden="true" />{t('Connect email')}</button>
    {starters.map(({ id, label, prompt }) => {
      const Icon = icons[id]
      return <button type="button" key={id} onClick={() => asksForApp(id) ? onApp(t(prompt)) : onDraft(t(prompt), starters.map(item => t(item.prompt)))}><Icon size={18} aria-hidden="true" />{t(label)}</button>
    })}
  </div>
}
