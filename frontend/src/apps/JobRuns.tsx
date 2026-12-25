import { useEffect, useState } from 'react'
import type { AppRequest } from './bridge'
import { appJobs, jobsCopy, jobSummary, type AppJob } from './jobs'

/** Part of the owner's menu, outside the app's frame. */
export function JobRuns({ id, language, request }: { id: string; language: string; request: AppRequest }) {
  const [open, setOpen] = useState(false), [jobs, setJobs] = useState<AppJob[]>(), [error, setError] = useState(false)
  const copy = jobsCopy(language)
  useEffect(() => {
    if (!open) return
    let live = true
    setJobs(undefined); setError(false)
    void appJobs(request, id).then(value => { if (live) setJobs(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, id, request])
  return <div>
    <button type="button" aria-expanded={open} onClick={() => setOpen(value => !value)}>{copy.title}</button>
    {open && <div style={{ padding: '0 12px 12px', fontSize: 12, overflowWrap: 'anywhere' }}>
      {jobs?.map(job => {
        const shown = jobSummary(job, language)
        return <section key={job.name} style={{ marginBottom: 12 }}>
          <strong>{job.name}</strong>
          {shown.times.map(line => <div key={line}>{line}</div>)}
          {shown.error && <div style={{ color: 'var(--danger, #c33d3d)', whiteSpace: 'pre-wrap', maxHeight: 130, overflowY: 'auto' }}>{shown.error}</div>}
        </section>
      })}
      {jobs?.length === 0 && <p>{copy.none}</p>}
      {error && <p role="alert">{copy.failed}</p>}
    </div>}
  </div>
}
