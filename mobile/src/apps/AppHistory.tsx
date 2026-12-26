import { useEffect, useState } from 'react'
import { Pressable, StyleSheet, Text, View } from 'react-native'
import { ArrowUpRight, History, Undo2, type LucideIcon } from 'lucide-react-native'
import type { WaitingList } from '../../../frontend/src/agents/waiting'
import type { AppRow } from '../../../frontend/src/apps/bridge'
import { useAppCache, useApps } from '../../../frontend/src/apps/cacheContext'
import { keptBuilds, restoreRecords, type KeptBuild } from '../../../frontend/src/apps/change'
import { changeText } from '../../../frontend/src/apps/changeText'
import { useAsked, useUndo } from '../../../frontend/src/apps/useChange'
import { AppIcon } from '../appIcons'
import { useLocale } from '../locale'
import { Button, edge, Hint, ink, s } from '../ui'

export function MenuRow({ label, icon: Icon, disabled, expanded, onPress }: { label: string; icon: LucideIcon; disabled?: boolean; expanded?: boolean; onPress: () => void }) {
  return <Pressable accessibilityRole="button" accessibilityState={{ disabled, expanded }} disabled={disabled} onPress={onPress} style={({ pressed }) => [styles.row, pressed && styles.pressed, disabled && s.disabled]}>
    <Icon size={21} strokeWidth={1.7} color="#252525" /><Text style={styles.label}>{label}</Text>
  </Pressable>
}

/** Undo of an app's last change, as a row of its menu or a button in its chat. */
export function UndoChange({ app, compact }: { app: AppRow; compact?: boolean }) {
  const { language } = useLocale(), { undo, note, busy } = useUndo(), label = changeText(language, busy ? 'undoing' : 'undo')
  return <>
    {app.undo && (compact ? <Button label={label} disabled={busy} onPress={() => void undo(app)} /> : <MenuRow label={label} icon={Undo2} disabled={busy} onPress={() => void undo(app)} />)}
    {note && <View accessibilityLiveRegion="polite" style={compact ? styles.wide : styles.note}><Hint error={note !== 'undone'}>{changeText(language, note)}</Hint></View>}
  </>
}

/** The kept builds of an app. Their copies of the records can be put back, which the owner approves on a card. */
export function AppVersions({ app, waiting, onRequest }: { app: AppRow; waiting: WaitingList; onRequest: (chat: string, id: string) => void }) {
  const { language } = useLocale(), cache = useAppCache()
  const [open, setOpen] = useState(false), [builds, setBuilds] = useState<KeptBuild[]>(), [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false), [refused, setRefused] = useState(false)
  const asked = useAsked(waiting, () => {})
  useEffect(() => {
    if (!open) return
    let live = true
    setFailed(false)
    keptBuilds(cache.request, app.id).then(list => { if (live) setBuilds(list) }, () => { if (live) setFailed(true) })
    return () => { live = false }
  }, [open, cache, app.id, app.build])
  async function restore(build: KeptBuild) {
    setBusy(true); setRefused(false)
    try { asked.wait(await restoreRecords(cache.request, app.id, build.id)) } catch { setRefused(true) }
    finally { setBusy(false) }
  }
  const when = (value: string) => new Date(value).toLocaleString(language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  return <View>
    <MenuRow label={changeText(language, 'versions')} icon={History} expanded={open} onPress={() => setOpen(!open)} />
    {open && <View style={styles.versions}>
      {!!builds?.length && <Hint>{changeText(language, 'restoreNote')}</Hint>}
      {asked.pending && <View accessibilityLiveRegion="polite" style={{ gap: 8 }}><Hint>{changeText(language, 'waiting')}</Hint><Button label={changeText(language, 'show')} onPress={() => onRequest(asked.pending!.chat, asked.pending!.id)} /></View>}
      {refused && <Hint error>{changeText(language, 'restoreFailed')}</Hint>}
      {builds?.map(build => <View key={build.id} style={styles.version}>
        <View style={{ flex: 1, minWidth: 110 }}><Text style={s.body}>{when(build.publishedAt)}</Text>{(build.live || !!build.undoneAt) && <Text style={s.meta}>{changeText(language, build.live ? 'live' : 'wasUndone')}</Text>}</View>
        <Button label={changeText(language, 'restore')} accessibilityLabel={changeText(language, 'restore') + ': ' + when(build.recordsAt)} disabled={busy || !!asked.pending} onPress={() => void restore(build)} />
      </View>)}
      {builds?.length === 0 && <Hint>{changeText(language, 'none')}</Hint>}
      {failed && <Hint error>{changeText(language, 'versionsFailed')}</Hint>}
    </View>}
  </View>
}

/** Stands in an app's own chat: the app, the way to it, and Undo of its last change. */
export function AppChatBar({ chat, onOpen }: { chat: string; onOpen: (id: string) => void }) {
  const { language } = useLocale(), app = useApps().rows?.find(row => row.chat && row.chat === chat)
  if (!app) return null
  return <View style={styles.bar}>
    <AppIcon app={app} box={30} size={17} /><Text numberOfLines={1} style={styles.title}>{app.title}</Text>
    <UndoChange key={app.id} app={app} compact />
    <Button label={changeText(language, 'open')} onPress={() => onOpen(app.id)}><ArrowUpRight size={16} color={ink} /></Button>
  </View>
}

const styles = StyleSheet.create({
  row: { minHeight: 52, flexDirection: 'row', alignItems: 'center', gap: 14, paddingHorizontal: 14, borderRadius: 12 },
  pressed: { backgroundColor: '#e9e9ec' }, label: { flex: 1, color: '#252525', fontSize: 16 },
  note: { paddingHorizontal: 14, paddingBottom: 8 }, wide: { flexBasis: '100%' },
  versions: { paddingHorizontal: 14, paddingBottom: 14, gap: 10 },
  version: { flexDirection: 'row', flexWrap: 'wrap', alignItems: 'center', gap: 8, paddingTop: 10, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: edge },
  bar: { flexDirection: 'row', flexWrap: 'wrap', alignItems: 'center', gap: 8, marginHorizontal: 16, marginBottom: 6, paddingVertical: 6, paddingHorizontal: 10, borderRadius: 16, borderWidth: 1, borderColor: edge, backgroundColor: '#fff' },
  title: { flex: 1, minWidth: 90, color: ink, fontSize: 14, fontWeight: '500' },
})
