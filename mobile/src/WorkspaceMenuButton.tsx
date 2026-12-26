import { Menu } from 'lucide-react-native'
import { Pressable, StyleSheet, View } from 'react-native'
import { useLocale } from './locale'
import { accent, ink } from './ui'

// One foreground control stays mounted while the drawer opens and closes.
export function WorkspaceMenuButton({ onPress, expanded = false, unread = false }: { onPress: () => void; expanded?: boolean; /** Some chat has something new. */ unread?: boolean }) {
  const { t } = useLocale()
  return <Pressable testID="workspace-menu-button" accessibilityRole="button" accessibilityLabel={t(expanded ? '收起会话列表' : '打开会话列表') + (unread && !expanded ? ', ' + t('New messages') : '')}
    accessibilityState={{ expanded }} onPress={onPress} style={({ pressed }) => [styles.button, pressed && styles.pressed]}>
    <Menu size={21} color={ink} strokeWidth={1.65} />
    {unread && !expanded && <View testID="workspace-menu-unread" style={styles.unread} />}
  </Pressable>
}

const styles = StyleSheet.create({
  button: { width: 44, height: 44, borderRadius: 22, backgroundColor: '#fff', borderWidth: StyleSheet.hairlineWidth, borderColor: '#e7e7e7', alignItems: 'center', justifyContent: 'center' },
  unread: { position: 'absolute', top: 9, right: 9, width: 9, height: 9, borderRadius: 5, borderWidth: 1.5, borderColor: '#fff', backgroundColor: accent },
  pressed: { backgroundColor: '#f1f1f1' },
})
