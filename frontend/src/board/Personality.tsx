import { useEffect, useState } from 'react'
import { useChief } from '../bots/chief'
import { useLocale } from '../locale'
import { mannerOf, manners, mannerText } from '../onboarding/steps'
import { checkInLabels, type CheckIns } from './board'
import type { BoardCalls } from './boardState'
import { mergedNotice, openPersonality, savePersonality, type PersonalityEdit, type PersonalityForm } from './personalityForm'

export function Personality({ calls }: { calls: BoardCalls }) {
  const { t } = useLocale()
  const { called } = useChief()
  const [page, setPage] = useState<PersonalityEdit>()
  const [status, setStatus] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => {
    let open = true
    openPersonality(calls).then(next => { if (open) setPage(next) }, () => { if (open) setStatus('Could not load this page.') })
    return () => { open = false }
  }, [calls])
  const form = page?.form
  const edit = (next: Partial<PersonalityForm>) => { setStatus(''); setPage(current => current && { ...current, form: { ...current.form, ...next } }) }
  return <section className="board-settings"><h2 className="settings-section-title">{t('Personality and memory')}</h2>
    {form && <form onSubmit={event => {
      event.preventDefault(); setBusy(true); setStatus('')
      savePersonality(calls, page).then(({ merged, ...next }) => { setPage(next); setStatus(merged ? mergedNotice : 'Saved') }, () => setStatus('Could not save. Try again.')).finally(() => setBusy(false))
    }}><fieldset disabled={busy}>
      <div className="board-chips" role="group" aria-label={t('Personality')}>{manners.map(item => <button key={item.id} type="button" aria-pressed={mannerOf(form.personality, t) === item} onClick={() => edit({ personality: mannerText(item, t) })}>{t(item.label)}</button>)}</div>
      <label>{t('Personality')}<textarea rows={4} maxLength={4000} placeholder={t('Describe how {name} should sound.', { name: called })} value={form.personality} onChange={event => edit({ personality: event.target.value })} /></label>
      <div className="board-field"><span>{t('Check-ins')}</span><div className="board-chips" role="radiogroup" aria-label={t('Check-ins')}>{(Object.keys(checkInLabels) as CheckIns[]).map(id => <button key={id} type="button" role="radio" aria-checked={form.checkIns === id} onClick={() => edit({ checkIns: id })}>{t(checkInLabels[id])}</button>)}</div></div>
      <p className="model-muted">{t('What {name} remembers. One fact per paragraph.', { name: called })}</p>
      <label>{t('About you')}<textarea rows={6} value={form.user} onChange={event => edit({ user: event.target.value })} /></label>
      <label>{t('Notes')}<textarea rows={6} value={form.notes} onChange={event => edit({ notes: event.target.value })} /></label>
      <button type="submit" className="primary-button">{t('Save')}</button>
    </fieldset></form>}
    {status && <p className="feedback" role="status">{t(status)}</p>}
  </section>
}
