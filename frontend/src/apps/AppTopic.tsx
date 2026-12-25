import { useState } from 'react'
import { Hash } from 'lucide-react'
import { appPath, type AppRequest, type AppRow } from './bridge'
import { usePlaces } from './placesContext'
import { placeText } from './placeText'

/** The choice of an app's topic in its menu. */
export function AppTopic({ app, language, request, t }: { app: AppRow; language: string; request: AppRequest; t: (text: string) => string }) {
  const places = usePlaces(), topics = places.active()
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  const current = app.topic ?? ''
  if (!topics.length && !current) return null
  async function choose(topic: string) {
    setBusy(true); setError('')
    try { await request(appPath(app.id), { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ topic }) }) }
    catch (error) { setError((error as { status?: number })?.status === 400 ? placeText(language, 'topicMissing') : t('Could not update. Please retry.')) }
    finally { setBusy(false) }
  }
  return <div className="app-topic">
    <label><Hash size={16} aria-hidden="true" /><span aria-hidden="true">{placeText(language, 'topic')}</span>
      <select aria-label={placeText(language, 'topic')} value={current} disabled={busy} onChange={event => void choose(event.target.value)}>
        <option value="">{placeText(language, 'noTopic')}</option>
        {current && !topics.some(topic => topic.slug === current) && <option value={current} disabled>{places.title(current)}</option>}
        {topics.map(topic => <option key={topic.slug} value={topic.slug}>{topic.title}</option>)}
      </select></label>
    {error && <p role="alert">{error}</p>}
  </div>
}
