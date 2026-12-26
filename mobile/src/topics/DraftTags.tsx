import { useMemo } from 'react'
import { StyleSheet, Text, View } from 'react-native'
import { Hash } from 'lucide-react-native'
import { useKnownApps, usePlaces } from '../../../frontend/src/apps/placesContext'
import { placeText } from '../../../frontend/src/apps/placeText'
import { mentionable, mentionParts } from '../../../frontend/src/chat/mentions'
import { appIcon } from '../appIcons'
import { useLocale } from '../locale'
import { ink, userBubble } from '../ui'

/** The topics and apps that can be named. */
export function useMentionable() {
  const apps = useKnownApps(), places = usePlaces()
  return useMemo(() => mentionable(apps, places.topics), [apps, places.topics])
}

/** The topics and apps that the message being written brings along. */
export function DraftTags({ text }: { text: string }) {
  const { language } = useLocale(), all = useMentionable()
  const tags = useMemo(() => text.includes('@') ? [...new Map(mentionParts(text, all).flatMap(part => typeof part === 'string' ? [] : [[part.kind + ':' + part.id, part] as const])).values()] : [], [text, all])
  if (!tags.length) return null
  return <View testID="draft-tags" accessibilityLabel={placeText(language, 'tag')} style={styles.tags}>{tags.map(tag => {
    const Icon = tag.kind === 'app' ? appIcon(tag.type) : Hash
    return <View key={tag.kind + ':' + tag.id} style={styles.tag}><Icon size={13} color={ink} /><Text numberOfLines={1} style={styles.name}>{tag.name}</Text></View>
  })}</View>
}

const styles = StyleSheet.create({
  tags: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, paddingHorizontal: 6 },
  tag: { flexDirection: 'row', alignItems: 'center', gap: 5, maxWidth: '100%', minHeight: 28, paddingHorizontal: 10, borderRadius: 14, backgroundColor: userBubble },
  name: { flexShrink: 1, color: ink, fontSize: 13 },
})
