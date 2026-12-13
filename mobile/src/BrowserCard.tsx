import { chatCardSurface } from './chatAppearance'
import { useState, useSyncExternalStore } from 'react'
import { Animated, Image, Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native'
import { Globe, X, ZoomIn, ZoomOut } from 'lucide-react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { browserTitle, operationLabel, type BrowserSession, type SessionBrowserState } from '../../frontend/src/browser/store'
import { useLocale } from './locale'
import { ink, muted, useReducedMotion } from './ui'
import { useImagePreviewGesture } from './useImagePreviewGesture'
import { useBlockWorkspaceGestures } from './WorkspaceGestures'

function BrowserPage({ session, close }: { session: BrowserSession; close: () => void }) {
  const { t } = useLocale(), reduced = useReducedMotion()
  const [viewport, setViewport] = useState({ width: 1, height: 1 }), [scale, setScale] = useState(1)
  const fit = Math.min(viewport.width / session.width, viewport.height / session.height)
  const size = { width: session.width * fit, height: session.height * fit }
  const gesture = useImagePreviewGesture({ close, disabled: false, reduced, image: size, viewport })
  const zoom = (next: number) => { next = Math.max(1, Math.min(4, next)); setScale(next); gesture.setScale(next) }
  return <View style={{ flex: 1 }}>
    <View style={styles.viewport} onLayout={({ nativeEvent: { layout } }) => setViewport({ width: layout.width, height: layout.height })} {...gesture.panHandlers}>
      {session.frame ? <Animated.View style={[size, { transform: [{ translateX: gesture.pan.x }, { translateY: gesture.pan.y }, { scale: gesture.zoom }] }]}><Image accessibilityLabel={t('Live browser page')} source={{ uri: session.frame }} resizeMode="contain" style={{ width: '100%', height: '100%' }} /></Animated.View> : <Text style={styles.placeholder}>{t('Waiting for page…')}</Text>}
    </View>
    <View style={styles.footer}><Text style={{ flex: 1, color: muted, fontSize: 12 }}>{t(operationLabel(session.latestOperation))}{session.latestOperation ? ` · ${session.latestOperation.action.replaceAll('_', ' ')}` : ''}</Text><Pressable onPress={() => zoom(scale - 1)} accessibilityRole="button" accessibilityLabel={t('Zoom out')} style={styles.icon}><ZoomOut size={20} color={ink}/></Pressable><Pressable onPress={() => zoom(scale + 1)} accessibilityRole="button" accessibilityLabel={t('Zoom in')} style={styles.icon}><ZoomIn size={20} color={ink}/></Pressable></View>
  </View>
}
function BrowserDetail({ session, store, close }: { session: BrowserSession; store: SessionBrowserState; close: () => void }) {
  const inset = useSafeAreaInsets(), { t } = useLocale()
  const [switching, setSwitching] = useState(false), [failed, setFailed] = useState(false)
  useBlockWorkspaceGestures()
  const select = async (tabId: string) => { setSwitching(true); setFailed(false); try { await store.selectTab(session.key, tabId) } catch { setFailed(true) } finally { setSwitching(false) } }
  return <Modal visible animationType="slide" onRequestClose={close} supportedOrientations={['portrait', 'landscape']}><View style={{ flex: 1, paddingTop: inset.top, paddingBottom: inset.bottom, backgroundColor: '#fff' }}>
    <View style={styles.header}><Globe size={20} color={ink}/><Text style={[styles.title, { flex: 1 }]} numberOfLines={1}>{browserTitle(session, t('Browser'))}</Text><Pressable onPress={close} style={styles.icon} accessibilityRole="button" accessibilityLabel={t('Collapse browser')}><X size={22} color={ink}/></Pressable></View>
    <View><ScrollView horizontal contentContainerStyle={styles.tabs}>{session.tabs.map(tab => <Pressable key={tab.tabId} disabled={switching} onPress={() => void select(tab.tabId)} accessibilityRole="tab" accessibilityState={{ selected: tab.active, disabled: switching }} accessibilityLabel={tab.title || tab.label || tab.url || tab.tabId} style={[styles.tab, tab.active && styles.activeTab]}><Text style={{ fontSize: 12, color: tab.active ? ink : muted }} numberOfLines={1}>{tab.label || tab.title || tab.url || tab.tabId}</Text></Pressable>)}</ScrollView></View>
    <Text style={styles.address} numberOfLines={1}>{session.url || t('Waiting for page…')}</Text>
    {failed && <Text style={styles.error}>{t('Could not switch browser tab. Try again.')}</Text>}
    <BrowserPage key={session.tabs.find(tab => tab.active)?.tabId ?? 'page'} session={session} close={close}/>
  </View></Modal>
}
export function BrowserCard({ store, browserKey, onClose }: { store: SessionBrowserState; browserKey: string; onClose: () => void }) {
  const session = useSyncExternalStore(store.subscribe, () => store.get(browserKey))
  const [expanded, setExpanded] = useState(false), { t } = useLocale(), reduced = useReducedMotion()
  if (!session) return null
  const title = browserTitle(session, t('Browser'))
  return <View style={styles.card}>
    <Pressable accessibilityRole="button" accessibilityLabel={t('Expand browser')} onPress={() => setExpanded(true)} style={({ pressed }) => [pressed && { opacity: .94, transform: [{ scale: reduced ? 1 : .985 }] }]}>
      <View style={styles.preview} pointerEvents="none" accessibilityElementsHidden importantForAccessibility="no-hide-descendants">{session.frame ? <Image source={{ uri: session.frame }} resizeMode="contain" style={{ width: '100%', height: '100%' }}/> : <View style={styles.placeholder}><Globe size={32} color="#8a9391"/><Text style={{ color: muted, fontSize: 12 }}>{t('Waiting for page…')}</Text></View>}</View>
      <View style={styles.info}><Globe size={29} color="#626e6b" strokeWidth={1.65}/><View style={{ flex: 1, gap: 2 }}><Text numberOfLines={1} style={styles.cardTitle}>{title}</Text><Text numberOfLines={1} style={styles.subtitle}>{t(operationLabel(session.latestOperation))}{session.latestOperation ? ` · ${session.latestOperation.action.replaceAll('_', ' ')}` : ''}</Text></View></View>
    </Pressable>
    <Pressable onPress={onClose} hitSlop={8} style={styles.dismiss} accessibilityRole="button" accessibilityLabel={t('Close browser preview')}><X size={15} color="#626e6b"/></Pressable>
    {expanded && <BrowserDetail session={session} store={store} close={() => setExpanded(false)}/>}
  </View>
}
const styles = StyleSheet.create({
  card: { width: 352, maxWidth: '100%', padding: 8, alignSelf: 'flex-start', ...chatCardSurface, marginVertical: 8 },
  preview: { width: '100%', aspectRatio: 8 / 5, overflow: 'hidden', borderRadius: 14, backgroundColor: '#f3f4f4' },
  info: { flexDirection: 'row', alignItems: 'center', minHeight: 68, gap: 12, paddingVertical: 10, paddingHorizontal: 8 },
  cardTitle: { fontSize: 15, fontWeight: '600', lineHeight: 20, color: '#272c2c' }, subtitle: { color: '#777e7b', fontSize: 13, lineHeight: 18 },
  dismiss: { position: 'absolute', right: 13, top: 13, padding: 5, borderRadius: 20, backgroundColor: '#ffffffdd' },
  header: { flexDirection: 'row', alignItems: 'center', paddingHorizontal: 16, paddingVertical: 8, gap: 10 }, title: { color: ink, fontSize: 15, fontWeight: '600' },
  tabs: { paddingHorizontal: 12, gap: 5 }, tab: { minWidth: 80, maxWidth: 220, padding: 10, borderTopLeftRadius: 8, borderTopRightRadius: 8, backgroundColor: '#f8f8fa' }, activeTab: { backgroundColor: '#e9ebeb' },
  address: { paddingHorizontal: 16, paddingVertical: 10, backgroundColor: '#e9ebeb', color: muted, fontSize: 12 }, error: { color: '#a54343', padding: 12 },
  viewport: { flex: 1, overflow: 'hidden', alignItems: 'center', justifyContent: 'center', backgroundColor: '#f3f4f4' }, placeholder: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 10 },
  footer: { flexDirection: 'row', alignItems: 'center', paddingHorizontal: 16, paddingVertical: 5, gap: 12, backgroundColor: '#fff' }, icon: { padding: 9 },
})
