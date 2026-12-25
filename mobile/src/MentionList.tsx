import { useMemo, useState } from 'react'
import { Pressable, ScrollView, StyleSheet, Text } from 'react-native'
import { Hash } from 'lucide-react-native'
import { useKnownApps, usePlaces } from '../../frontend/src/apps/placesContext'
import { placeText } from '../../frontend/src/apps/placeText'
import { insertMention, mentionable, mentionAt, mentionChoices, type Mention } from '../../frontend/src/chat/mentions'
import { appIcon } from './appIcons'
import { useLocale } from './locale'
import { edge, ink, muted } from './ui'

type Selection = { start: number; end: number }

/** Completes `@` in the message box with the names of apps and topics. */
export function useMentions(text: string, write: (text: string) => void) {
  const apps = useKnownApps(), places = usePlaces()
  const all = useMemo(() => mentionable(apps, places.topics), [apps, places.topics])
  const [caret, setCaret] = useState(-1)
  // Where the caret goes after a choice. The next event of the box gives it back.
  const [placed, setPlaced] = useState<Selection>()
  // The new text can arrive before the new caret; a caret behind the text waits for it.
  const at = caret >= 0 && caret <= text.length ? mentionAt(text, caret) : undefined
  const choices = at ? mentionChoices(all, at.query) : []
  return {
    choices,
    choose(mention: Mention) {
      const next = insertMention(text, caret, mention)
      write(next.text)
      setCaret(next.caret)
      setPlaced({ start: next.caret, end: next.caret })
    },
    field: {
      ...(placed && { selection: placed }),
      onSelectionChange: ({ nativeEvent: { selection } }: { nativeEvent: { selection: Selection } }) => {
        setPlaced(undefined)
        setCaret(selection.start === selection.end ? selection.start : -1)
      },
    },
  }
}

export function MentionList({ mentions: { choices, choose } }: { mentions: ReturnType<typeof useMentions> }) {
  const { language } = useLocale()
  if (!choices.length) return null
  return <ScrollView testID="mention-list" keyboardShouldPersistTaps="always" nestedScrollEnabled accessibilityLabel={placeText(language, 'tag')} style={styles.list} contentContainerStyle={{ padding: 5 }}>
    {choices.map(item => {
      const Icon = item.kind === 'app' ? appIcon(item.type) : Hash
      return <Pressable key={item.kind + ':' + item.id} accessibilityRole="button" accessibilityLabel={item.name + ', ' + placeText(language, item.kind)} onPress={() => choose(item)} style={({ pressed }) => [styles.item, pressed && { backgroundColor: '#f1f1f1' }]}>
        <Icon size={19} color={ink} strokeWidth={1.7} />
        <Text numberOfLines={1} style={styles.name}>{item.name}</Text>
        <Text style={styles.kind}>{placeText(language, item.kind)}</Text>
      </Pressable>
    })}
  </ScrollView>
}

const styles = StyleSheet.create({
  list: { maxHeight: 210, flexGrow: 0, borderRadius: 20, borderWidth: 1, borderColor: edge, backgroundColor: '#fff' },
  item: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 46, paddingHorizontal: 12, borderRadius: 15 },
  name: { flex: 1, color: ink, fontSize: 16, lineHeight: 22 },
  kind: { color: muted, fontSize: 12 },
})
