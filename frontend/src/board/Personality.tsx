import { useEffect, useState } from 'react'
import { useChief } from '../bots/chief'
import { useLocale } from '../locale'
import { mannerOf, manners, mannerText } from '../onboarding/steps'
import { checkInLabels, type Board, type CheckIns } from './board'
import type { BoardCalls } from './boardState'

type Form = Pick<Board, 'personality' | 'checkIns'>

/** How Kami sounds and how often it writes. What it remembers is on the Memory page. */
export function Personality({ calls }: { calls: BoardCalls }) {
  const { t } = useLocale()
  const { called } = useChief()
  const [saved, setSaved] = useState<Form>(), [form, setForm] = useState<Form>()
  const [status, setStatus] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => {
    let open = true
    calls.load().then(({ personality, checkIns }) => { if (open) { setSaved({ personality, checkIns }); setForm({ personality, checkIns }) } }, () => { if (open) setStatus('Could not load this page.') })
    return () => { open = false }
  }, [calls])
  const edit = (next: Partial<Form>) => { setStatus(''); setForm(current => current && { ...current, ...next }) }
  async function save(form: Form, saved: Form) {
    // Only what was changed here, since another device may have changed the rest.
    const changes: Partial<Form> = { ...(form.personality !== saved.personality && { personality: form.personality }), ...(form.checkIns !== saved.checkIns && { checkIns: form.checkIns }) }
    setBusy(true); setStatus('')
    try {
      if (Object.keys(changes).length) await calls.configure(changes)
      setSaved(form); setStatus('Saved')
    } catch { setStatus('Could not save. Try again.') } finally { setBusy(false) }
  }
  return <section className="board-settings"><h2 className="settings-section-title">{t('Personality')}</h2>
    {form && saved && <form onSubmit={event => { event.preventDefault(); void save(form, saved) }}><fieldset disabled={busy}>
      <div className="board-chips" role="group" aria-label={t('Personality')}>{manners.map(item => <button key={item.id} type="button" aria-pressed={mannerOf(form.personality, t) === item} onClick={() => edit({ personality: mannerText(item, t) })}>{t(item.label)}</button>)}</div>
      <label>{t('Personality')}<textarea rows={4} maxLength={4000} placeholder={t('Describe how {name} should sound.', { name: called })} value={form.personality} onChange={event => edit({ personality: event.target.value })} /></label>
      <div className="board-field"><span>{t('Check-ins')}</span><div className="board-chips" role="radiogroup" aria-label={t('Check-ins')}>{(Object.keys(checkInLabels) as CheckIns[]).map(id => <button key={id} type="button" role="radio" aria-checked={form.checkIns === id} onClick={() => edit({ checkIns: id })}>{t(checkInLabels[id])}</button>)}</div></div>
      <button type="submit" className="primary-button">{t('Save')}</button>
    </fieldset></form>}
    {status && <p className="feedback" role="status">{t(status)}</p>}
  </section>
}
