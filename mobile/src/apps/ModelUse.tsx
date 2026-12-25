import { useEffect, useState } from 'react'
import { Pressable, Text, View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { modelUse, modelUseCopy, modelUseLines, type ModelUseReport } from '../../../frontend/src/apps/askUsage'
import { useLocale } from '../locale'
import { Hint } from '../ui'

export function ModelUse({ id }: { id: string }) {
  const cache = useAppCache(), { language } = useLocale(), copy = modelUseCopy(language)
  const [open, setOpen] = useState(false), [report, setReport] = useState<ModelUseReport>(), [error, setError] = useState(false)
  useEffect(() => {
    if (!open) return
    let live = true
    setReport(undefined); setError(false)
    void modelUse(cache.request, id).then(value => { if (live) setReport(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, cache, id])
  return <View>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} onPress={() => setOpen(value => !value)} style={{ padding: 14, minHeight: 52 }}><Text style={{ fontSize: 16 }}>{copy.title}</Text></Pressable>
    {open && <View style={{ paddingHorizontal: 14, paddingBottom: 14 }}>
      {report && modelUseLines(report, language).map(line => <Hint key={line}>{line}</Hint>)}
      {error && <Hint error>{copy.failed}</Hint>}
    </View>}
  </View>
}
