import { useEffect, useRef } from 'react'
import { Animated, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native'
import type { AppRow } from '../../frontend/src/apps/bridge'
import { placeText } from '../../frontend/src/apps/placeText'
import { AppIcon } from './appIcons'
import { useLocale } from './locale'
import { edge, ink, muted, useReducedMotion } from './ui'

export const pinnedHeight = 64

/** The pinned apps above a chat, each with its live line. They lie over the chat, so folding them away moves no message. */
export function PinnedApps({ apps, top, folded, onOpen }: { apps: AppRow[]; top: number; folded: boolean; onOpen: (id: string) => void }) {
  const { language } = useLocale(), reduced = useReducedMotion()
  const shown = useRef(new Animated.Value(folded ? 0 : 1)).current
  useEffect(() => {
    const animation = Animated.timing(shown, { toValue: folded ? 0 : 1, duration: reduced ? 0 : 200, useNativeDriver: true })
    animation.start()
    return () => animation.stop()
  }, [folded, reduced, shown])
  return <Animated.View testID="pinned-apps" pointerEvents={folded ? 'none' : 'box-none'} accessibilityElementsHidden={folded} importantForAccessibility={folded ? 'no-hide-descendants' : 'auto'}
    style={[styles.row, { top, opacity: shown, transform: [{ translateY: shown.interpolate({ inputRange: [0, 1], outputRange: [-pinnedHeight, 0] }) }] }]}>
    <ScrollView horizontal showsHorizontalScrollIndicator={false} keyboardShouldPersistTaps="handled" accessibilityLabel={placeText(language, 'pinned')} contentContainerStyle={styles.apps}>
      {apps.map(app => <Pressable key={app.id} accessibilityRole="button" accessibilityLabel={app.title + (app.tile ? ', ' + app.tile : '')} onPress={() => onOpen(app.id)} style={({ pressed }) => [styles.app, pressed && styles.pressed]}>
        <AppIcon app={app} box={34} size={18} />
        <View style={styles.text}>
          <Text numberOfLines={1} style={styles.name}>{app.title}</Text>
          {!!app.tile && <Text numberOfLines={1} style={styles.tile}>{app.tile}</Text>}
        </View>
      </Pressable>)}
    </ScrollView>
  </Animated.View>
}

const styles = StyleSheet.create({
  row: { position: 'absolute', left: 0, right: 0 },
  apps: { gap: 8, paddingHorizontal: 16, paddingVertical: 7 },
  app: { flexDirection: 'row', alignItems: 'center', gap: 9, height: 50, maxWidth: 210, paddingLeft: 7, paddingRight: 14, borderRadius: 16, borderWidth: 1, borderColor: edge, backgroundColor: '#fff' },
  text: { flexShrink: 1 },
  name: { color: ink, fontSize: 14, lineHeight: 19, fontWeight: '500' },
  tile: { color: muted, fontSize: 12, lineHeight: 16 },
  pressed: { backgroundColor: '#f1f1f1' },
})
