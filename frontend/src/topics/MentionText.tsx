import { useMemo } from 'react'
import { Hash } from 'lucide-react'
import { AppIcon } from '../apps/AppIcon'
import { useKnownApps, usePlaces } from '../apps/placesContext'
import { placeText } from '../apps/placeText'
import { mentionable, mentionParts, type Mention } from '../chat/mentions'
import { useLocale } from '../locale'
import './topics.css'

const Icon = ({ item, size }: { item: Mention; size: number }) => item.kind === 'app' ? <AppIcon app={{ type: item.type ?? 'other' }} size={size} /> : <Hash size={size} aria-hidden="true" />
function useParts(text: string) {
  const apps = useKnownApps(), places = usePlaces()
  return useMemo(() => text.includes('@') ? mentionParts(text, mentionable(apps, places.topics)) : [text], [text, apps, places.topics])
}

/** What the owner wrote, with the topics and apps that it names as chips. */
export function MentionText({ text }: { text: string }) {
  return <>{useParts(text).map((part, index) => typeof part === 'string' ? part : <span key={index} className="mention-chip"><Icon item={part} size={13} />{part.text.slice(1)}</span>)}</>
}

/** The topics and apps that the message being written brings along. */
export function DraftTags({ text }: { text: string }) {
  const { language } = useLocale()
  const tags = [...new Map(useParts(text).filter(part => typeof part !== 'string').map(part => [part.kind + ':' + part.id, part])).values()]
  return tags.length ? <ul className="draft-tags" aria-label={placeText(language, 'tag')}>{tags.map(tag => <li key={tag.kind + ':' + tag.id} className="mention-chip"><Icon item={tag} size={13} />{tag.name}</li>)}</ul> : null
}
