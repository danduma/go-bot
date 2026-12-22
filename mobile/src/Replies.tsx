import { Pressable, StyleSheet, Text, View } from 'react-native'
import { ink, s } from './ui'

/** One-tap answers offered at the end of the latest message. */
export function Replies({ options, choose, disabled }: { options: string[]; choose: (text: string) => void; disabled?: boolean }) {
  return <View style={{ gap: 8 }}>{options.map(option => <Pressable key={option} accessibilityRole="button" disabled={disabled} onPress={() => choose(option)}
    style={({ pressed }) => [styles.reply, (pressed || disabled) && s.pressed]}><Text style={styles.label}>{option}</Text></Pressable>)}</View>
}
const styles = StyleSheet.create({
  reply: { minHeight: 48, justifyContent: 'center', paddingHorizontal: 16, paddingVertical: 11, borderRadius: 16, borderWidth: 1, borderStyle: 'dashed', borderColor: '#92969d' },
  label: { color: ink, fontSize: 16, lineHeight: 22 },
})
