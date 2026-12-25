import { useEffect, useRef, useState } from 'react'
import { View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { recordStatusCopy } from '../../../frontend/src/apps/recordStatus'
import type { RecordStatus } from '../../../frontend/src/apps/records'
import { useLocale } from '../locale'
import { Button, Hint } from '../ui'
import { watchMobileRecords } from './records'

/** Feed notifications and local saves wake page watches, including in airplane mode. */
export function useAppRecords(id: string, tell: () => void, readOnly = false) {
  const cache = useAppCache(), { language } = useLocale(), copy = recordStatusCopy(language)
  const notify = useRef(tell)
  notify.current = tell
  const [status, setStatus] = useState<RecordStatus>({ pending: 0 })
  useEffect(() => watchMobileRecords(cache, id, () => notify.current(), setStatus), [cache, id])
  return !readOnly && (status.pending > 0 || status.error) ? <View style={{ paddingHorizontal: 16, paddingVertical: 8 }}>
    <Hint error={!!status.error}>{(status.approval ? copy[2] : status.error ? copy[1] : copy[0]) + (status.error ? ' (' + status.error + ')' : '')}</Hint>
    {!!(status.approval || status.error && (!status.refused || status.pending > status.refused)) && <Button label={copy[3]} onPress={() => void cache.records(id).sync().catch(() => {})} />}
    {!!status.refused && <Button label={copy[4]} onPress={() => void cache.records(id).discardRefused().catch(() => {})} />}
  </View> : null
}
