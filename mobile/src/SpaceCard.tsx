import { chatCardSurface } from './chatAppearance'
import { useRef, useState, type ComponentRef } from 'react'
import { Pressable, StyleSheet, Text, View } from 'react-native'
import { BookOpen, Briefcase, ChessKnight, HeartPulse, Layers2, LayoutDashboard, Map, ShoppingCart, Wallet } from 'lucide-react-native'
import { spaceIconName } from '../../frontend/src/spaces/icons'
import type { SpacePresentation } from '../../frontend/src/spaces/bridge'
import { useCachedSpace, useSpaceCache } from '../../frontend/src/spaces/cacheContext'
import { SpaceDocument } from './SpaceDocument'
import { useVideoVisibility } from './VideoViewport'
import { useLocale } from './locale'
import { useReducedMotion } from './ui'
const icons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }
export function SpaceCard({ space, onOpen }: { space: SpacePresentation; onOpen: (id: string) => void }) {
  const { t } = useLocale(), reduced = useReducedMotion()
  const cache = useSpaceCache(), entry = useCachedSpace(space.id), view = entry.view
  const root = useRef<ComponentRef<typeof View>>(null), visibility = useVideoVisibility(root)
  const [width, setWidth] = useState(288)
  const Icon = icons[spaceIconName(view?.space.type)], title = view?.space.title ?? t('Space')
  return <Pressable ref={root} collapsable={false} accessibilityRole="button" accessibilityLabel={t('Open space: {title}', { title })} onPress={() => onOpen(space.id)}
    style={({ pressed }) => [styles.card, { opacity: pressed ? .94 : 1, transform: [{ scale: pressed && !reduced ? .985 : 1 }] }]}>
    <View onLayout={event => setWidth(event.nativeEvent.layout.width)} style={styles.preview} pointerEvents="none" accessibilityElementsHidden importantForAccessibility="no-hide-descendants">
      {view?.html && visibility.near ? <View style={[styles.document, { transform: [{ scale: width / 390 }] }]}>
        <SpaceDocument key={entry.generation + ":" + view.data.updatedAt} id={space.id} html={view.html} request={cache.previewRequest} readOnly />
      </View> : <View style={styles.placeholder}><Icon size={32} color="#8a9391" strokeWidth={1.35} />{entry.error && <Text style={styles.note}>{t('Preview unavailable')}</Text>}</View>}
    </View>
    <View style={styles.info}><Icon size={29} color="#626e6b" strokeWidth={1.65} /><View style={styles.label}><Text numberOfLines={1} style={styles.title}>{title}</Text><Text style={styles.subtitle}>{t('Space')}</Text></View></View>
    <View pointerEvents="box-only" style={StyleSheet.absoluteFill} importantForAccessibility="no" />
  </Pressable>
}
const styles = StyleSheet.create({
  card: { width: 304, maxWidth: '100%', padding: 8, alignSelf: 'flex-start', ...chatCardSurface },
  preview: { width: '100%', aspectRatio: 8 / 5, overflow: 'hidden', borderRadius: 14, backgroundColor: '#f3f4f4' },
  document: { position: 'absolute', top: 0, left: 0, width: 390, height: 844, transformOrigin: 'top left' },
  placeholder: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 10 },
  note: { color: '#8a9391', fontSize: 12 },
  info: { flexDirection: 'row', alignItems: 'center', minHeight: 64, gap: 12, paddingVertical: 10, paddingHorizontal: 8 },
  label: { flex: 1, gap: 1 },
  title: { fontSize: 15, fontWeight: '600', lineHeight: 20, color: '#272c2c' },
  subtitle: { fontSize: 13, lineHeight: 18, color: '#777e7b' },
})
