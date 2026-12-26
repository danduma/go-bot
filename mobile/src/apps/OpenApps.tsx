import { useCallback, useContext, useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import { BackHandler, Keyboard, Pressable, StyleSheet, Text, useWindowDimensions, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { ChevronLeft, Ellipsis } from 'lucide-react-native'
import type { AppRow } from '../../../frontend/src/apps/bridge'
import { useAppCache, useApps, useCachedApp } from '../../../frontend/src/apps/cacheContext'
import { changeText } from '../../../frontend/src/apps/changeText'
import { undoChange } from '../../../frontend/src/apps/useChange'
import { AppShell } from '../../../frontend/src/apps/shell'
import { AppActionsSheet } from '../AppActionsSheet'
import { Bell, BellContext } from '../agents/Bell'
import { AppDocument } from '../AppDocument'
import { useLocale } from '../locale'
import { Button, Hint, IconButton, ink } from '../ui'
import type { MobileAppCache } from './cache'
import { ChangeRequest } from './ChangeRequest'
import { appBar, usePhoneEnvironment } from './environment'
import { recentApps } from './recentApps'
import { ShellButtons, useShell } from './ShellView'
import { appBuildText } from './strings'

type Props = { active: boolean; selectedId?: string; bottomInset: number; onExit: () => void; onChange: (id: string, text: string) => Promise<boolean> }

/** The selected app, with the ones used just before it kept out of sight, so that returning is immediate. */
export function OpenApps({ selectedId, active, ...props }: Props) {
  const cache = useAppCache(), [recent, setRecent] = useState<string[]>([]), [, redraw] = useState(0)
  const kept = recentApps(recent, selectedId, id => cache.isDeleted(id))
  if (kept !== recent) setRecent(kept)
  useEffect(() => cache.subscribe('@apps', () => redraw(n => n + 1)), [cache])
  // In a fixed order: moving a native view in the list could restart its page.
  return <>{[...kept].sort().map(id => <View key={id} style={{ flex: 1, display: id === selectedId ? 'flex' : 'none' }}>
    <OpenApp {...props} id={id} visible={id === selectedId} active={active && id === selectedId} />
  </View>)}</>
}

function OpenApp({ id, visible, active, bottomInset, onExit, onChange }: Omit<Props, 'selectedId'> & { id: string; visible: boolean }) {
  const cache = useAppCache() as MobileAppCache, entry = useCachedApp(id), list = useApps(), { t, language } = useLocale()
  const live = list.rows?.find(row => row.id === id)
  const app: AppRow | undefined = entry.view?.app ?? live
  const inset = useSafeAreaInsets(), { width, height } = useWindowDimensions(), compact = width > height
  const [menu, setMenu] = useState(false), waiting = useContext(BellContext)!
  const shell = useMemo(() => new AppShell(), []), state = useShell(shell)
  const say = (key: Parameters<typeof changeText>[1]) => shell.handle('ui.message', { text: changeText(language, key) })
  shell.fix = live?.chat ? () => { void onChange(id, changeText(language, 'fixRequest')).then(() => shell.clear('problem'), () => shell.handle('ui.message', { text: appBuildText(language, 'changeFailed') })) } : undefined
  shell.undo = live?.undo ? () => { void undoChange(cache, live).then(say) } : undefined
  const look = entry.view?.presentation, { colors } = usePhoneEnvironment(look)
  const floating = look?.titleBar === 'floating', colored = look?.titleBar === 'accent'
  const color = colored ? colors.buttonText : ink, behind = floating ? '#fff' : undefined
  const back = useCallback(async () => {
    if (Keyboard.isVisible()) { Keyboard.dismiss(); return }
    if (await shell.back()) return
    onExit()
  }, [shell, onExit])
  useEffect(() => {
    if (!active) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => { void back(); return true })
    return () => listener.remove()
  }, [active, back])
  useEffect(() => { if (!visible) setMenu(false) }, [visible])
  if (!app) return <View style={{ paddingTop: inset.top + 74, paddingHorizontal: 20 }}>
    <Hint error={list.error}>{t(list.error ? 'Could not load apps.' : 'Loading…')}</Hint><Button label={t('Back')} onPress={onExit} />
  </View>
  return <View style={[styles.page, { paddingBottom: bottomInset }]}>
    <View pointerEvents="box-none" style={[styles.bar, { paddingTop: inset.top + (compact ? 2 : 10), minHeight: inset.top + appBar(compact), paddingBottom: compact ? 2 : 12, paddingLeft: 16 + inset.left, paddingRight: 16 + inset.right },
      colored && { backgroundColor: colors.button, borderBottomWidth: 0 }, floating && styles.floating]}>
      <IconButton label={t('Back')} style={{ backgroundColor: behind }} onPress={() => void back()}><ChevronLeft size={23} color={color} strokeWidth={1.7} /></IconButton>
      <Text numberOfLines={1} accessibilityLabel={app.title} style={[styles.title, { color }, floating && { opacity: 0 }]}>{state.title || app.title}</Text>
      <ShellButtons shell={shell} color={color} background={behind} />
      {visible && <Bell color={color} background={behind} />}
      <Pressable accessibilityRole="button" accessibilityLabel={t('App actions')} onPress={() => setMenu(true)}
        style={({ pressed }) => [styles.more, { backgroundColor: behind }, (pressed || menu) && !colored && styles.pressed]}>
        <Ellipsis size={23} color={color} strokeWidth={1.7} />
      </Pressable>
    </View>
    {!app.published ? <Hint>{t('This app is waiting for its first publication.')}</Hint>
      : <CachedDocument id={id} title={app.title} visible={visible} paused={!active} shell={shell} />}
    <ChangeRequest send={text => onChange(id, text)} openChat={live?.chat ? () => waiting.onChat(live.chat!) : undefined} />
    {menu && <AppActionsSheet app={app} onClose={() => setMenu(false)} />}
  </View>
}

function CachedDocument({ id, title, visible, paused, shell }: { id: string; title: string; visible: boolean; paused: boolean; shell: AppShell }) {
  const cache = useAppCache() as MobileAppCache
  const entry = useCachedApp(id), { t, language } = useLocale()
  const subscribe = useCallback((fn: () => void) => cache.builds.subscribe(id, fn), [cache, id])
  const local = useSyncExternalStore(subscribe, () => cache.builds.get(id))
  // Only an app on the screen keeps its build. One that is out of sight takes the newest at once.
  useEffect(() => {
    if (!visible) return
    void cache.visit(id).catch(() => {})
    const releases = [cache.hold(id), cache.builds.hold(id)]
    return () => releases.forEach(release => release())
  }, [cache, id, visible])
  const request = useMemo(() => cache.pageRequest(id), [cache, id, local.build])
  return <View style={{ flex: 1 }}>
    {local.progress && <Hint>{appBuildText(language, 'downloading') + ' ' + Math.min(100, Math.round(local.progress.loaded * 100 / Math.max(1, local.progress.total))) + '%'}</Hint>}
    {local.ready && <Button label={changeText(language, 'ready')} onPress={() => void cache.builds.activate(id).catch(() => {})} />}
    {local.folder && entry.view?.html ? <AppDocument key={id + ':' + local.build} id={id} title={title} build={local.build} folder={local.folder} paused={paused} html={entry.view.html} request={request} look={entry.view.presentation} shell={shell} />
      : <View><Hint error={entry.error || local.error}>{t(entry.error || local.error ? 'Could not open app.' : 'Loading…')}</Hint>{(entry.error || local.error) && <Button label={t('Retry')} onPress={() => void cache.visit(id).catch(() => {})} />}</View>}
  </View>
}

const styles = StyleSheet.create({
  page: { flex: 1, backgroundColor: '#fff' },
  bar: { flexDirection: 'row', alignItems: 'center', gap: 8, borderBottomWidth: .5, borderBottomColor: '#e9e9e9' },
  floating: { position: 'absolute', top: 0, left: 0, right: 0, zIndex: 2, borderBottomWidth: 0 },
  title: { flex: 1, fontSize: 17, fontWeight: '500', letterSpacing: -.25 },
  more: { width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center' },
  pressed: { backgroundColor: '#f1f1f1' },
})
