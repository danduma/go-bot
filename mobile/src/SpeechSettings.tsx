import { useEffect, useState } from 'react'
import { Text } from 'react-native'
import type { Controller } from './api'
import { useLocale } from './locale'
import { Button, Field, Hint, Panel, SheetScroll, s } from './ui'
import { speechSources, speechDestinations, speechPath, type SpeechSettings as Settings } from '../../frontend/src/chat/voiceStream'
export function SpeechSettings({ api }: { api: Controller }) {
  const { t } = useLocale()
  const [value, setValue] = useState<Settings>(), [key, setKey] = useState(''), [message, setMessage] = useState(''), [busy, setBusy] = useState(false)
  useEffect(() => { const life = new AbortController(); void api.request<Settings>(speechPath + '/settings', { signal: life.signal }).then(setValue, () => { if (!life.signal.aborted) setMessage('Could not load speech settings.') }); return () => life.abort() }, [api])
  async function save() {
    setBusy(true); setMessage('')
    try { setValue(await api.request<Settings>(speechPath + '/settings', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...value, apiKey: key }) })); setKey(''); setMessage('Saved') }
    catch { setMessage('Could not save speech settings.') } finally { setBusy(false) }
  }
  return <SheetScroll>
    {value && <Panel>
      <Text style={s.body}>{t('Speech service')}</Text>
      {Object.entries(speechSources).map(([id, label]) => <Button disabled={busy} key={id} primary={value.source === id} label={t(label)} onPress={() => setValue({ ...value, source: id as Settings['source'] })} />)}
      <Hint>{t(speechDestinations[value.source])}</Hint>
      {value.source === 'local' && <><Text style={s.caption}>{t('Local service URL')}</Text><Field editable={!busy} label={t('Local service URL')} value={value.localUrl} onChangeText={localUrl => setValue({ ...value, localUrl })} autoCapitalize="none" autoCorrect={false} /></>}
      {value.source === 'outside' && <><Text style={s.caption}>{t('API key')}</Text><Field editable={!busy} label={t('API key')} secureTextEntry value={key} onChangeText={setKey} autoCapitalize="none" autoCorrect={false} placeholder={value.hasApiKey ? t('API key saved') : ''} /></>}
      <Hint>{t('Recording keeps going through pauses. Tap the microphone again to stop.')}</Hint>
      <Button label={t('Save')} disabled={busy} onPress={() => void save()} />
    </Panel>}
    {!!message && <Hint>{t(message)}</Hint>}
  </SheetScroll>
}
