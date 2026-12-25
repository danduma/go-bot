import { Pressable, StyleSheet, Text, View } from 'react-native'
import { Check } from 'lucide-react-native'
import type { OfferedReplies } from '../../frontend/src/chat/marks'
import { accent, ink, s, wash } from './ui'

/** One-tap answers. After one was picked they stay, and show which. */
export function Replies({ offer: { options, chosen }, choose, disabled }: { offer: OfferedReplies; choose: (text: string) => void; disabled?: boolean }) {
  const closed = disabled || chosen !== undefined
  return <View style={{ gap: 8 }}>{options.map((option, index) => {
    const selected = option === chosen
    return <Pressable key={index} accessibilityRole="button" accessibilityState={{ selected, disabled: closed }} disabled={closed} onPress={() => choose(option)}
      style={({ pressed }) => [styles.reply, selected && styles.chosen, (pressed || closed && !selected) && s.pressed]}>
      <Text style={styles.label}>{option}</Text>{selected && <Check size={18} color={accent} />}
    </Pressable>
  })}</View>
}
const styles = StyleSheet.create({
  reply: { minHeight: 48, flexDirection: 'row', alignItems: 'center', gap: 10, paddingHorizontal: 16, paddingVertical: 11, borderRadius: 16, borderWidth: 1, borderStyle: 'dashed', borderColor: '#92969d' },
  chosen: { borderStyle: 'solid', borderColor: accent, backgroundColor: wash },
  label: { flex: 1, color: ink, fontSize: 16, lineHeight: 22 },
})
