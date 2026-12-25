import { useEffect, useState } from 'react'
import { Pressable, Text, View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { appJobs, jobsCopy, jobSummary, type AppJob } from '../../../frontend/src/apps/jobs'
import { useLocale } from '../locale'
import { Hint } from '../ui'

export function JobRuns({ id }: { id: string }) {
  const cache = useAppCache(), { language } = useLocale(), copy = jobsCopy(language)
  const [open, setOpen] = useState(false), [jobs, setJobs] = useState<AppJob[]>(), [error, setError] = useState(false)
  useEffect(() => {
    if (!open) return
    let live = true
    setJobs(undefined); setError(false)
    void appJobs(cache.request, id).then(value => { if (live) setJobs(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, cache, id])
  return <View>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} onPress={() => setOpen(value => !value)} style={{ padding: 14, minHeight: 52 }}><Text style={{ fontSize: 16 }}>{copy.title}</Text></Pressable>
    {open && <View style={{ paddingHorizontal: 14, paddingBottom: 14, gap: 12 }}>
      {jobs?.map(job => {
        const shown = jobSummary(job, language)
        return <View key={job.name}>
          <Text style={{ fontWeight: '500' }}>{job.name}</Text>
          {shown.times.map(line => <Hint key={line}>{line}</Hint>)}
          <Hint error>{shown.error}</Hint>
        </View>
      })}
      {jobs?.length === 0 && <Hint>{copy.none}</Hint>}
      {error && <Hint error>{copy.failed}</Hint>}
    </View>}
  </View>
}
