import { useEffect, useState } from 'react'
import { AccessibilityInfo, Pressable, StyleSheet, Text, View } from 'react-native'
import * as Clipboard from 'expo-clipboard'
import { ArrowRight, Copy, Info, PencilLine, Reply, X } from 'lucide-react-native'
import { copiedText, quickReactions, type ChatMark, type MessageLink as Link, type MessageQuote } from '../../frontend/src/chat/marks'
import { plainText } from '../../frontend/src/chat/plainText'
import { changeText } from '../../frontend/src/apps/changeText'
import type { Message } from '../../frontend/src/chat/transcript'
import { useChief } from './Bit'
import { useLocale } from './locale'
import { updatedText } from './topics/updatedText'
import { edge, Hint, IconButton, ink, muted, s, Sheet, SheetScroll, userBubble } from './ui'

/** The earlier message that one answers. In the message box it can be removed. */
export function Quote({ quote, onRemove }: { quote: MessageQuote; onRemove?: () => void }) {
  const { t } = useLocale()
  const { called } = useChief()
  return <View style={styles.quote}>
    <View style={{ flexShrink: 1, flexGrow: onRemove ? 1 : 0 }}>
      <Text style={styles.author}>{quote.role === 'user' ? t('You') : called}</Text>
      <Text numberOfLines={2} style={s.meta}>{plainText(quote.text) || t('附件')}</Text>
    </View>
    {onRemove && <IconButton label={t('Remove quote')} onPress={onRemove}><X size={16} color={muted} /></IconButton>}
  </View>
}

/** Leads to the chat with the whole result. The Host sets it, so it does not depend on Kami's words. */
export function MessageLink({ link, open }: { link: Link; open: (link: Link) => void }) {
  const { language } = useLocale()
  return <Pressable accessibilityRole="button" onPress={() => open(link)} style={({ pressed }) => [styles.link, pressed && s.pressed]}>
    <Text numberOfLines={1} style={styles.linkText}>{changeText(language, 'link', link.title)}</Text><ArrowRight size={16} color={ink} />
  </Pressable>
}

/** The later message in the same chat that corrects or adds to an answer. The Host sets it. */
export type MessageUpdate = { messageId: string; seq: number }
/** Stands under an answer that is no longer the last word, and leads to what was said after it. */
export function UpdatedLink({ update, open }: { update: MessageUpdate; open: (update: MessageUpdate) => void }) {
  const { language } = useLocale(), text = updatedText(language)
  return <Pressable testID="message-updated" accessibilityRole="button" accessibilityLabel={text.updated} accessibilityHint={text.show} onPress={() => open(update)} style={({ pressed }) => [styles.updated, pressed && s.pressed]}>
    <PencilLine size={14} color={muted} /><Text style={styles.updatedText}>{text.updated}</Text>
  </Pressable>
}

/** The reaction on a message. The owner's own one can be taken back with a tap. */
export function Reaction({ emoji, remove }: { emoji: string; remove?: () => void }) {
  const { t } = useLocale()
  return <Pressable disabled={!remove} accessibilityRole={remove ? 'button' : 'text'} accessibilityLabel={remove ? emoji + ' · ' + t('Remove reaction') : emoji} onPress={remove} hitSlop={9}
    style={({ pressed }) => [styles.reaction, pressed && s.pressed]}><Text style={styles.emoji}>{emoji}</Text></Pressable>
}

/** What a long press on a message offers. */
export function MessageActionsSheet({ message, mark, react, reply, why, close }: { message: Message; mark?: ChatMark; react: (emoji: string) => void; reply: () => void; /** Shows the notes that entered this reply. */ why?: () => void; close: () => void }) {
  const { t } = useLocale()
  const [failed, setFailed] = useState(false)
  const text = copiedText(message)
  return <Sheet title={t('Message actions')} onClose={close}>{afterClose => <SheetScroll>
    {message.role === 'assistant' && <View style={styles.picker}>{quickReactions.map(emoji => <Pressable key={emoji} accessibilityRole="button" accessibilityLabel={t('React') + ' ' + emoji}
      accessibilityState={{ selected: mark?.user === emoji }} onPress={() => afterClose(() => react(emoji))} style={({ pressed }) => [styles.pick, mark?.user === emoji && styles.picked, pressed && s.pressed]}>
      <Text style={{ fontSize: 26 }}>{emoji}</Text></Pressable>)}</View>}
    <Pressable accessibilityRole="button" onPress={() => afterClose(reply)} style={({ pressed }) => [s.row, styles.action, pressed && s.pressed]}><Reply size={20} color={ink} /><Text style={s.body}>{t('Reply')}</Text></Pressable>
    {!!text && <Pressable accessibilityRole="button" style={({ pressed }) => [s.row, styles.action, pressed && s.pressed]}
      onPress={() => { Clipboard.setStringAsync(text).then(() => afterClose(() => {}), () => setFailed(true)) }}><Copy size={20} color={ink} /><Text style={s.body}>{t('Copy')}</Text></Pressable>}
    {why && <Pressable accessibilityRole="button" onPress={() => afterClose(why)} style={({ pressed }) => [s.row, styles.action, pressed && s.pressed]}><Info size={20} color={ink} /><Text style={s.body}>{t('Why this?')}</Text></Pressable>}
    {failed && <Hint error>{t('Copy failed. Try again.')}</Hint>}
  </SheetScroll>}</Sheet>
}

/** A long press cannot be found with a screen reader, so messages then have a button for it. */
export function useScreenReader() {
  const [on, setOn] = useState(false)
  useEffect(() => {
    void AccessibilityInfo.isScreenReaderEnabled().then(setOn)
    const listener = AccessibilityInfo.addEventListener('screenReaderChanged', setOn)
    return () => listener.remove()
  }, [])
  return on
}

const styles = StyleSheet.create({
  quote: { flexDirection: 'row', alignItems: 'center', gap: 6, paddingLeft: 10, borderLeftWidth: 3, borderLeftColor: '#c3c7ce' },
  link: { alignSelf: 'flex-start', maxWidth: '100%', minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 7, paddingHorizontal: 14, borderRadius: 22, borderWidth: 1, borderColor: edge, backgroundColor: '#fff' },
  linkText: { flexShrink: 1, color: ink, fontSize: 15 },
  updated: { alignSelf: 'flex-start', minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 6, paddingRight: 12 },
  updatedText: { color: muted, fontSize: 14, textDecorationLine: 'underline' },
  author: { color: ink, fontSize: 13, fontWeight: '600' },
  reaction: { minWidth: 36, height: 28, alignItems: 'center', justifyContent: 'center', paddingHorizontal: 8, borderRadius: 14, borderWidth: 1, borderColor: edge, backgroundColor: '#fff' },
  emoji: { fontSize: 15 },
  picker: { flexDirection: 'row', justifyContent: 'space-between' },
  pick: { width: 50, height: 50, alignItems: 'center', justifyContent: 'center', borderRadius: 25 },
  picked: { backgroundColor: userBubble },
  action: { minHeight: 50 },
})
