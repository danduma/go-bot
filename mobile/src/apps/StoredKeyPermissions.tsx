import { useEffect, useState } from 'react'
import { Pressable, Switch, Text, View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { fetchPermissions, saveFetchPermission, fetchPermissionCopy, type FetchPermission } from '../../../frontend/src/apps/fetchPermissions'
import { useLocale } from '../locale'
import { Hint } from '../ui'
import { StoredKeyForm } from './StoredKeyForm'

export function FetchPermissions({ id }: { id: string }) {
  const cache = useAppCache(), { language } = useLocale(), copy = fetchPermissionCopy(language)
  const [open, setOpen] = useState(false), [rows, setRows] = useState<FetchPermission[]>(), [error, setError] = useState(false), [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!open) return
    let live = true
    setRows(undefined); setError(false)
    void fetchPermissions(cache.request, id).then(value => { if (live) setRows(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, cache, id])
  async function save(row: FetchPermission) {
    setBusy(true); setError(false)
    const next = { ...row, allowChanges: !row.allowChanges }
    try { await saveFetchPermission(cache.request, id, next); setRows(value => value?.map(item => item.address === next.address ? next : item)) }
    catch { setError(true) }
    finally { setBusy(false) }
  }
  return <View>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} onPress={() => setOpen(value => !value)} style={{ padding: 14, minHeight: 52 }}><Text style={{ fontSize: 16 }}>{copy[0]}</Text></Pressable>
    {open && <View style={{ padding: 14 }}>
      {rows?.map(row => <View key={row.address} style={{ marginBottom: 12 }}><Text>{row.address}</Text><Text>{copy[1]}</Text><Switch accessibilityLabel={row.address + ': ' + copy[1]} value={row.allowChanges} disabled={busy} onValueChange={() => void save(row)} /></View>)}
      {rows?.length === 0 && <Hint>{copy[3]}</Hint>}
      {error && <Hint error>{copy[2]}</Hint>}
      <StoredKeyForm id={id} onChange={value => { setRows(value); setError(false) }} />
    </View>}
  </View>
}
