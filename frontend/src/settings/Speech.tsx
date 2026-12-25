import { useEffect, useState } from 'react'
import './speech.css'
import { request } from '../api/controller'
import { useLocale } from '../locale'
import { speechSources, speechDestinations, speechPath, type SpeechSettings } from '../chat/voiceStream'
export function Speech({ userId }: { userId: string }) {
  const { t } = useLocale()
  const [value, setValue] = useState<SpeechSettings>(), [key, setKey] = useState(''), [message, setMessage] = useState(''), [saving, setSaving] = useState(false)
  useEffect(() => { const life = new AbortController(); void request<SpeechSettings>(speechPath + '/settings', { signal: life.signal }, userId).then(setValue, () => { if (!life.signal.aborted) setMessage('Could not load speech settings.') }); return () => life.abort() }, [userId])
  async function save() {
    setSaving(true); setMessage('')
    try { setValue(await request<SpeechSettings>(speechPath + '/settings', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...value, apiKey: key }) }, userId)); setKey(''); setMessage('Saved') }
    catch { setMessage('Could not save speech settings.') } finally { setSaving(false) }
  }
  return <section className="speech-settings"><h2 className="settings-section-title">{t('Speech')}</h2>
    {value && <form onSubmit={event => { event.preventDefault(); void save() }}>
      <label htmlFor="speech-service">{t('Speech service')}</label><select id="speech-service" aria-label={t('Speech service')} disabled={saving} value={value.source} onChange={event => setValue({ ...value, source: event.target.value as SpeechSettings['source'] })}>
        {Object.entries(speechSources).map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
      </select>
      <p className="model-muted">{t(speechDestinations[value.source])}</p>
      {value.source === 'local' && <label>{t('Local service URL')} <input disabled={saving} value={value.localUrl} onChange={event => setValue({ ...value, localUrl: event.target.value })} /></label>}
      {value.source === 'outside' && <label>{t('API key')} <input disabled={saving} type="password" autoComplete="off" value={key} placeholder={value.hasApiKey ? t('API key saved') : ''} onChange={event => setKey(event.target.value)} /></label>}
      <p className="model-muted">{t('Recording keeps going through pauses. Tap the microphone again to stop.')}</p>
      <button type="submit" disabled={saving}>{t('Save')}</button>
    </form>}
    {message && <p role="status">{t(message)}</p>}
  </section>
}
