import React, { useEffect, useState } from 'react'
import { app, type AppRecord } from '@kami/apps'

type Item = { title: string; done: boolean }
const checklist = app.records.collection<Item>('items')
export default function App() {
  const [items, setItems] = useState<AppRecord<Item>[]>()
  const [text, setText] = useState(''),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  async function load() {
    try {
      setItems(await checklist.list())
      setError('')
    } catch {
      setError('Could not load. Please retry.')
    }
  }
  useEffect(() => {
    return checklist.watch({}, rows => { setItems(rows); setError('') }, () => setError('Could not load. Please retry.'))
  }, [])
  const savedAt = items?.map(item => item.updatedAt).sort().at(-1)
  async function save(change: () => Promise<unknown>, clearText = false) {
    if (!items || busy) return
    setBusy(true)
    try {
      await change()
      setItems(await checklist.list())
      if (clearText) setText('')
      setError('')
    } catch {
      setError('Could not save. Please retry; your text is still here.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <main>
      <style>{`
      body{background:#f5f7fa;padding:24px 16px}main{max-width:700px;background:white;border:1px solid #e3e8ee;border-radius:20px;padding:28px;box-shadow:0 12px 40px #22334408}
      h1{font-size:28px;letter-spacing:-.8px;margin:0 0 10px}p,small{color:#667489;line-height:1.6}
      button{border:1px solid #d6dee8;border-radius:10px;background:#f7f9fc;color:#253954;padding:9px 14px}button:disabled{opacity:.5;cursor:default}
      form{display:flex;align-items:end;gap:10px;margin-top:24px}form label{flex:1;font-size:13px;color:#516074}input:not([type=checkbox]){display:block;width:100%;margin-top:7px;padding:10px 12px;border:1px solid #ccd6e3;border-radius:10px}
      form button{background:#345d88;color:white;border-color:#345d88}ul{padding:0;list-style:none;margin:20px 0}li{padding:14px 0;border-bottom:1px solid #edf0f5}li label{display:flex;gap:12px;align-items:center}input[type=checkbox]{width:18px;height:18px;accent-color:#345d88}
      [role=alert]{background:#fff4ed;padding:12px;border-radius:10px;color:#8d4427}@media(max-width:420px){main{padding:20px}form{flex-direction:column;align-items:stretch}}
    `}</style>
      <h1>My checklist</h1>
      <p>Keep track of what matters.</p>
      <button onClick={load} disabled={busy}>
        Reload
      </button>
      {error && <p role="alert">{error}</p>}
      {!items ? (
        <p>Loading…</p>
      ) : (
        <>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (text.trim()) void save(() => checklist.put({ title: text.trim(), done: false }), true)
            }}
          >
            <label>
              New item <input value={text} onChange={(e) => setText(e.target.value)} disabled={busy} />
            </label>
            <button disabled={busy || !text.trim()}>Add</button>
          </form>
          {!items.length && <p>Your list is empty. Add the first item.</p>}
          <ul>
            {items.map((item) => (
              <li key={item.id}>
                <label>
                  <input
                    type="checkbox"
                    checked={item.value.done}
                    disabled={busy}
                    onChange={() => void save(() => checklist.patch(item.id, { done: !item.value.done }))}
                  />
                  {item.value.title}
                </label>
              </li>
            ))}
          </ul>
          {savedAt && <small>Saved: {new Date(savedAt).toLocaleString()}</small>}
        </>
      )}
    </main>
  )
}
