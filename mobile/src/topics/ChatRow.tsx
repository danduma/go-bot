import type { ReactNode } from 'react'
import { Pressable, StyleSheet, Text, View, type LayoutChangeEvent } from 'react-native'
import type { LucideIcon } from 'lucide-react-native'
import { useLocale } from '../locale'
import { accent } from '../ui'

export type Asking = 'approval' | 'question' | null | undefined

/** How many messages are new. The row around it says it to a screen reader. */
export function UnreadMark({ count }: { count: number }) {
  return count > 0 ? <View testID="unread-mark" style={rowStyles.unread}><Text maxFontSizeMultiplier={1.2} style={rowStyles.count}>{count > 99 ? '99+' : count}</Text></View> : null
}

/** One line in the list of chats. A long press opens its menu. */
export function ChatRow({ title, note, icon: Icon, selected, asking, unread, disabled, inside, before, after, menu, onPress, onLayout }: {
  title: string; note?: string; icon: LucideIcon; selected: boolean; asking?: Asking; unread: number; disabled?: boolean
  /** Stands under its topic. */
  inside?: boolean; before?: ReactNode; after?: ReactNode
  menu?: { label: string; open: () => void }; onPress: () => void; onLayout?: (event: LayoutChangeEvent) => void
}) {
  const { t } = useLocale()
  const label = [title, note, asking && t(asking === 'approval' ? 'Approval needed' : 'Answer needed'), unread > 0 && t('Unread messages: {count}', { count: unread })].filter(Boolean).join(', ')
  return <View onLayout={onLayout} style={[rowStyles.line, inside && rowStyles.inside, selected && rowStyles.selected]}>
    {before}
    <Pressable accessibilityRole="button" accessibilityLabel={label} accessibilityState={{ selected, disabled }} disabled={disabled} onPress={onPress} onLongPress={menu?.open}
      accessibilityActions={menu && [{ name: 'longpress', label: menu.label }]} onAccessibilityAction={menu?.open}
      style={({ pressed }) => [rowStyles.row, !!before && { paddingLeft: 0 }, pressed && rowStyles.pressed]}>
      <Icon size={inside ? 19 : 22} color="#202020" strokeWidth={1.7} />
      <View style={rowStyles.copy}><Text numberOfLines={1} style={[rowStyles.label, inside && { fontSize: 16 }, unread > 0 && { fontWeight: '600' }]}>{title}</Text>
        {!!note && <Text numberOfLines={1} style={rowStyles.note}>{note}</Text>}</View>
      <UnreadMark count={unread} />
      {!!asking && <View style={rowStyles.attention} />}
    </Pressable>
    {after}
  </View>
}

export const rowStyles = StyleSheet.create({
  line: { flexDirection: 'row', alignItems: 'center', minHeight: 44, borderRadius: 23, marginHorizontal: -9 },
  inside: { marginLeft: 23 },
  selected: { backgroundColor: '#f0f0f2' },
  row: { flex: 1, minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 14, borderRadius: 23 },
  pressed: { backgroundColor: '#e6e6e6' },
  copy: { flex: 1 },
  label: { color: '#181818', fontSize: 18, lineHeight: 24, letterSpacing: -.3 },
  note: { color: '#777', fontSize: 12, lineHeight: 16 },
  attention: { width: 6, height: 6, borderRadius: 3, backgroundColor: '#bd8738' },
  unread: { minWidth: 20, height: 20, paddingHorizontal: 6, borderRadius: 10, alignItems: 'center', justifyContent: 'center', backgroundColor: accent },
  count: { color: '#fff', fontSize: 11, lineHeight: 15, fontWeight: '700' },
})
