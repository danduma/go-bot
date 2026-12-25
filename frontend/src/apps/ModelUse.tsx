import { useEffect, useState } from 'react'
import type { AppRequest } from './bridge'
import { modelUse, modelUseCopy, modelUseLines, type ModelUseReport } from './askUsage'

/** Part of the owner's menu, outside the app's frame. */
export function ModelUse({ id, language, request }: { id: string; language: string; request: AppRequest }) {
  const [open, setOpen] = useState(false), [report, setReport] = useState<ModelUseReport>(), [error, setError] = useState(false)
  const copy = modelUseCopy(language)
  useEffect(() => {
    if (!open) return
    let live = true
    setReport(undefined); setError(false)
    void modelUse(request, id).then(value => { if (live) setReport(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, id, request])
  return <div>
    <button type="button" aria-expanded={open} onClick={() => setOpen(value => !value)}>{copy.title}</button>
    {open && <div style={{ padding: '0 12px 12px', fontSize: 12 }}>
      {report && modelUseLines(report, language).map(line => <p key={line}>{line}</p>)}
      {error && <p role="alert">{copy.failed}</p>}
    </div>}
  </div>
}
