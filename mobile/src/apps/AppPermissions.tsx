import { useEffect, useState } from 'react'
import { Pressable, Switch, Text, TextInput, View } from 'react-native'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { appGrants, saveAppGrants, listAppConnectors, appGrantsCopy, type AppGrants, type AppGrantsView, type ConnectorSummary } from '../../../frontend/src/apps/grants'
import { useLocale } from '../locale'
import { Hint } from '../ui'

export function AppPermissions({ id }: { id: string }) {
  const cache = useAppCache(), { language } = useLocale(), copy = appGrantsCopy(language)
  const [open, setOpen] = useState(false), [view, setView] = useState<AppGrantsView>()
  const [connectors, setConnectors] = useState<ConnectorSummary[]>([]), [origin, setOrigin] = useState('')
  const [busy, setBusy] = useState(false), [error, setError] = useState(false)
  useEffect(() => {
    if (!open) return
    let live = true
    setView(undefined); setError(false)
    void Promise.all([appGrants(cache.request, id), listAppConnectors(cache.request)]).then(([value, connections]) => {
      if (live) { setView(value); setConnectors(connections) }
    }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, cache, id])
  async function save(changes: Partial<AppGrants>): Promise<boolean> {
    if (!view || busy) return false
    setBusy(true); setError(false)
    try { setView(await saveAppGrants(cache.request, id, { ...view, ...changes })); return true }
    catch { setError(true); return false }
    finally { setBusy(false) }
  }
  function toggle(label: string, value: boolean, change: (value: boolean) => void, disabled = false) {
    return <View style={{ flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
      <Text style={{ flex: 1 }}>{label}</Text>
      <Switch accessibilityLabel={label} value={value} disabled={busy || disabled} onValueChange={change} />
    </View>
  }
  function button(label: string, onPress: () => void, disabled = false, accessibilityLabel = label) {
    return <Pressable accessibilityRole="button" accessibilityLabel={accessibilityLabel} disabled={busy || disabled} onPress={onPress} style={{ minHeight: 44, justifyContent: 'center', opacity: busy || disabled ? .5 : 1 }}>
      <Text style={{ color: '#315eae' }}>{label}</Text>
    </Pressable>
  }
  return <View>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} disabled={busy} onPress={() => setOpen(value => !value)} style={{ padding: 14, minHeight: 52 }}><Text style={{ fontSize: 16 }}>{copy.title}</Text></Pressable>
    {open && <View style={{ padding: 14, gap: 12 }}>
      {!view && !error && <Hint>{copy.loading}</Hint>}
      {view && <>
        {toggle(copy.allowAsk, view.allowAsk, value => { void save({ allowAsk: value }) })}
        {toggle(copy.allowJobs, view.allowJobs, value => { void save({ allowJobs: value }) })}
        {!view.hasJobs && <Hint>{copy.noJobs}</Hint>}
        <Text style={{ fontWeight: '500' }}>{copy.network}</Text>
        {!!view.declaredNetwork.length && <>
          <Hint>{copy.declaredNetwork}</Hint>
          {view.declaredNetwork.map(address => <Text key={address} selectable>{address}</Text>)}
        </>}
        <Hint>{copy.addedNetwork}</Hint>
        {view.networkOrigins.map(address => <View key={address} style={{ flexDirection: 'row', alignItems: 'center', gap: 12 }}>
          <Text selectable style={{ flex: 1 }}>{address}</Text>
          {button(copy.remove, () => { void save({ networkOrigins: view.networkOrigins.filter(value => value !== address) }) }, false, copy.remove + ': ' + address)}
        </View>)}
        <TextInput accessibilityLabel={copy.addedNetwork} placeholder={copy.originPlaceholder} value={origin} onChangeText={setOrigin} editable={!busy} autoCapitalize="none" autoCorrect={false} keyboardType="url" style={{ borderWidth: 1, borderColor: '#c9c9ce', borderRadius: 8, padding: 10, minHeight: 44, color: '#252525' }} />
        {button(copy.add, () => { void save({ networkOrigins: [...view.networkOrigins, origin.trim()] }).then(saved => { if (saved) setOrigin('') }) }, !origin.trim())}
        <Text style={{ fontWeight: '500' }}>{copy.connections}</Text>
        {connectors.map(connection => <View key={connection.id}>
          {toggle(connection.name, view.connections.includes(connection.id), value => { void save({ connections: value ? [...view.connections, connection.id] : view.connections.filter(id => id !== connection.id) }) })}
          <Hint>{[connection.service, connection.account].filter(Boolean).join(' · ')}</Hint>
        </View>)}
        {!connectors.length && <Hint>{copy.noConnections}</Hint>}
        {toggle(copy.allowConnectionWrites, view.allowConnectionWrites, value => { void save({ allowConnectionWrites: value }) }, !view.connections.length)}
      </>}
      {error && <View accessibilityRole="alert"><Hint error>{copy.failed}</Hint></View>}
    </View>}
  </View>
}
