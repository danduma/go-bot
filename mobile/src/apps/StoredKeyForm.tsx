import { useState } from 'react'
import { View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { deleteFetchKey, fetchKeyCopy, fetchKeyProblem, saveFetchKey } from '../../../frontend/src/apps/fetchKeys'
import type { FetchPermission } from '../../../frontend/src/apps/fetchPermissions'
import { useLocale } from '../locale'
import { Button, Field, Hint } from '../ui'

/** Stores, replaces and removes keys. The Host lists only their addresses, so a key is named by hand. */
export function StoredKeyForm({ id, onChange }: { id: string; onChange: (rows: FetchPermission[]) => void }) {
  const cache = useAppCache(), { language } = useLocale(), copy = fetchKeyCopy(language)
  const [name, setName] = useState(''), [address, setAddress] = useState(''), [header, setHeader] = useState('Authorization'), [value, setValue] = useState('')
  const [busy, setBusy] = useState(false), [note, setNote] = useState(''), [problem, setProblem] = useState('')
  async function change(run: () => Promise<FetchPermission[]>, done: string) {
    setBusy(true); setNote(''); setProblem('')
    try { onChange(await run()); setName(''); setAddress(''); setValue(''); setNote(done) }
    catch (error) { setProblem(fetchKeyProblem(error, language)) }
    finally { setBusy(false) }
  }
  const named = !!name.trim()
  return <View style={{ gap: 12 }}>
    <Hint>{copy.hint}</Hint>
    <Field label={copy.name} editable={!busy} autoCorrect={false} maxLength={100} value={name} onChangeText={setName} />
    <Field label={copy.address} editable={!busy} autoCorrect={false} keyboardType="url" placeholder="https://api.example.com" value={address} onChangeText={setAddress} />
    <Field label={copy.header} editable={!busy} autoCorrect={false} value={header} onChangeText={setHeader} />
    <Field label={copy.value} editable={!busy} autoCorrect={false} secureTextEntry maxLength={16384} placeholder="Bearer …" value={value} onChangeText={setValue} />
    <Button label={copy.save} primary disabled={busy || !named || !address.trim() || !header.trim() || !value.trim()} onPress={() => void change(() => saveFetchKey(cache.request, id, { name, address, header, value }), copy.saved)} />
    <Button label={copy.remove} soft dangerTone disabled={busy || !named} onPress={() => void change(() => deleteFetchKey(cache.request, id, name), copy.removed)} />
    <Hint>{note}</Hint>
    <Hint error>{problem}</Hint>
  </View>
}
