import { FetchPermissions } from './apps/StoredKeyPermissions'
import { JobRuns } from './apps/JobRuns'
import { ModelUse } from './apps/ModelUse'
import { useState } from 'react'
import { ActivityIndicator, Pressable, Text, View } from 'react-native'
import { Pin, Trash2, type LucideIcon } from 'lucide-react-native'
import { useAppCache } from '../../frontend/src/apps/cacheContext'
import { appPath, type AppRow } from '../../frontend/src/apps/bridge'
import { Sheet, SheetScroll, Hint } from './ui'
import { useLocale } from './locale'
import { AppTopic } from './AppTopic'

export function AppActionsSheet({ app, onClose }: { app: AppRow; onClose: () => void }) {
  const cache = useAppCache(), { t } = useLocale()
  const [confirming, setConfirming] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('')
  async function update(changes: Partial<AppRow>) {
    if (busy) return
    setBusy(true); setError('')
    try {
      await cache.request(appPath(app.id), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...app, ...changes }) })
      onClose()
    } catch { setError('Could not update. Please retry.') }
    finally { setBusy(false) }
  }
  async function remove() {
    if (busy) return
    setBusy(true); setError('')
    try { await cache.deleteApp(app.id); onClose() }
    catch { setError('Could not delete app. Please retry.') }
    finally { setBusy(false) }
  }
  function action(label: string, Icon: LucideIcon, onPress: () => void, destructive = false) {
    const color = destructive ? '#c33d3d' : '#252525'
    return <Pressable accessibilityRole="button" disabled={busy} onPress={onPress} style={({ pressed }) => ({ minHeight: 52, flexDirection: 'row', alignItems: 'center', gap: 14, paddingHorizontal: 14, borderRadius: 12, backgroundColor: pressed ? '#e9e9ec' : 'transparent', opacity: busy ? .5 : 1 })}>
      <Icon size={21} strokeWidth={1.7} color={color} /><Text style={{ color, fontSize: 16, fontWeight: '400' }}>{t(label)}</Text>
    </Pressable>
  }
  return <Sheet title={t(confirming ? 'Delete app?' : 'App actions')} onClose={onClose} beforeDismiss={dismiss => { if (!busy) dismiss() }}>{() => <SheetScroll>
    <Text numberOfLines={2} style={{ fontSize: 17, lineHeight: 24, fontWeight: '500', color: '#252525', marginBottom: 8 }}>{app.title}</Text>
    {confirming ? <>
      <Text style={{ fontSize: 14, lineHeight: 23, color: '#737373' }}>{t('This will permanently delete this app, its saved data, project files and uploaded files. This cannot be undone.')}</Text>
      <View style={{ flexDirection: 'row', gap: 10, marginTop: 22 }}>
        <Pressable accessibilityRole="button" disabled={busy} onPress={() => { setConfirming(false); setError('') }} style={{ flex: 1, minHeight: 48, borderRadius: 14, backgroundColor: '#e9e9ec', alignItems: 'center', justifyContent: 'center' }}><Text style={{ color: '#333', fontSize: 15 }}>{t('Cancel')}</Text></Pressable>
        <Pressable accessibilityRole="button" disabled={busy} onPress={() => void remove()} style={{ flex: 1, minHeight: 48, borderRadius: 14, backgroundColor: '#c33d3d', flexDirection: 'row', gap: 8, alignItems: 'center', justifyContent: 'center', opacity: busy ? .6 : 1 }}>
          {busy && <ActivityIndicator color="#fff" size="small" />}<Text style={{ color: '#fff', fontSize: 15, fontWeight: '500' }}>{t(busy ? 'Deleting…' : 'Delete app')}</Text>
        </Pressable>
      </View>
    </> : <View>
      <AppTopic app={app} />
      <FetchPermissions key={app.id} id={app.id} />
      <JobRuns key={app.id + ':jobs'} id={app.id} />
      <ModelUse key={app.id + ':use'} id={app.id} />
      {action(app.pinned ? 'Unpin' : 'Pin', Pin, () => void update({ pinned: !app.pinned }))}
      <View style={{ height: 1, backgroundColor: '#e1e1e5', marginVertical: 6 }} />
      {action('Delete app', Trash2, () => setConfirming(true), true)}
    </View>}
    <Hint error>{t(error)}</Hint>
  </SheetScroll>}</Sheet>
}
