import { useEffect, useMemo, useState } from 'react'
import { request } from '../api/controller'
import { useLocale } from '../locale'
import { boardApi, checkInLabels, type CheckIns } from './board'

export function Personality({ userId }: { userId: string }) {
  const { t } = useLocale()
  const calls = useMemo(() => boardApi((path, init) => request(path, init, userId)), [userId])
  const [form, setForm] = useState<{ personality: string; checkIns: CheckIns; user: string; notes: string }>()
  const [status, setStatus] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => {
    Promise.all([calls.load(), calls.memory()]).then(([board, memory]) => setForm({ personality: board.personality, checkIns: board.checkIns, ...memory }), () => setStatus('Could not load this page.'))
  }, [calls])
  const edit = (next: Partial<NonNullable<typeof form>>) => { setStatus(''); setForm(current => current && { ...current, ...next }) }
  return <section className="board-settings"><h2 className="settings-section-title">{t('Personality and memory')}</h2>
    {form && <form onSubmit={event => {
      event.preventDefault(); setBusy(true); setStatus('')
      Promise.all([calls.configure({ personality: form.personality, checkIns: form.checkIns }), calls.saveMemory({ user: form.user, notes: form.notes })])
        .then(() => setStatus('Saved'), () => setStatus('Could not save. Try again.')).finally(() => setBusy(false))
    }}>
      <label>{t('Personality')}<textarea rows={4} maxLength={4000} placeholder={t('Describe how Go Bot should sound.')} value={form.personality} onChange={event => edit({ personality: event.target.value })} /></label>
      <div className="board-field"><span>{t('Check-ins')}</span><div className="board-chips" role="radiogroup" aria-label={t('Check-ins')}>{(Object.keys(checkInLabels) as CheckIns[]).map(id => <button key={id} type="button" role="radio" aria-checked={form.checkIns === id} onClick={() => edit({ checkIns: id })}>{t(checkInLabels[id])}</button>)}</div></div>
      <p className="model-muted">{t('What Go Bot remembers. One fact per paragraph.')}</p>
      <label>{t('About you')}<textarea rows={6} value={form.user} onChange={event => edit({ user: event.target.value })} /></label>
      <label>{t('Notes')}<textarea rows={6} value={form.notes} onChange={event => edit({ notes: event.target.value })} /></label>
      <button type="submit" className="primary-button" disabled={busy}>{t('Save')}</button>
    </form>}
    {status && <p className="feedback" role="status">{t(status)}</p>}
  </section>
}
