import { useState } from 'react'
import type { AppRequest } from './bridge'
import type { FetchPermission } from './fetchPermissions'
import { deleteFetchKey, fetchKeyCopy, fetchKeyProblem, saveFetchKey } from './fetchKeys'

/** Stores, replaces and removes keys. The Host lists only their addresses, so a key is named by hand. */
export function StoredKeyForm({ id, language, request, onChange }: { id: string; language: string; request: AppRequest; onChange: (rows: FetchPermission[]) => void }) {
  const [name, setName] = useState(''), [address, setAddress] = useState(''), [header, setHeader] = useState('Authorization'), [value, setValue] = useState('')
  const [busy, setBusy] = useState(false), [note, setNote] = useState(''), [problem, setProblem] = useState('')
  const copy = fetchKeyCopy(language)
  async function change(run: () => Promise<FetchPermission[]>, done: string) {
    setBusy(true); setNote(''); setProblem('')
    try { onChange(await run()); setName(''); setAddress(''); setValue(''); setNote(done) }
    catch (error) { setProblem(fetchKeyProblem(error, language)) }
    finally { setBusy(false) }
  }
  return <form className="app-key-form" onSubmit={event => { event.preventDefault(); void change(() => saveFetchKey(request, id, { name, address, header, value }), copy.saved) }}>
    <p>{copy.hint}</p>
    <label>{copy.name}<input required disabled={busy} maxLength={100} autoComplete="off" autoCapitalize="none" spellCheck={false} value={name} onChange={event => setName(event.target.value)} /></label>
    <label>{copy.address}<input required disabled={busy} inputMode="url" autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="https://api.example.com" value={address} onChange={event => setAddress(event.target.value)} /></label>
    <label>{copy.header}<input required disabled={busy} autoComplete="off" autoCapitalize="none" spellCheck={false} value={header} onChange={event => setHeader(event.target.value)} /></label>
    <label>{copy.value}<input required disabled={busy} type="password" autoComplete="new-password" maxLength={16384} placeholder="Bearer …" value={value} onChange={event => setValue(event.target.value)} /></label>
    <button type="submit" disabled={busy}>{copy.save}</button>
    <button type="button" disabled={busy || !name.trim()} onClick={() => void change(() => deleteFetchKey(request, id, name), copy.removed)}>{copy.remove}</button>
    {note && <p role="status">{note}</p>}
    {problem && <p role="alert">{problem}</p>}
  </form>
}
