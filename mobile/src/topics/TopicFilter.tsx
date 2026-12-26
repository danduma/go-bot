import { useTopics } from '../../../frontend/src/topics/useTopics'
import { TopicChips } from '../AppTopic'
import { useLocale } from '../locale'

/** Shows one topic of a page, or everything. */
export function TopicFilter({ topic, onTopic }: { topic?: string; onTopic: (slug?: string) => void }) {
  const { t } = useLocale(), topics = useTopics()
  // An archived topic is offered only while it is the one that is shown.
  const shown = topics.topics.filter(item => !item.archived || item.slug === topic)
  if (!shown.length && !topic) return null
  return <TopicChips label={t('Filter by topic')} items={[{ slug: '', title: t('All') }, ...shown]} chosen={topic ?? ''} onChoose={slug => onTopic(slug || undefined)} />
}
