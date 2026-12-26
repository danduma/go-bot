import { useLocale } from '../locale'
import { useTopics } from './useTopics'
import './topics.css'

/** Shows one topic of a page, or everything. */
export function TopicFilter({ topic, onTopic }: { topic?: string; onTopic: (slug?: string) => void }) {
  const { t } = useLocale(), topics = useTopics()
  // An archived topic is offered only while it is the one that is shown.
  const shown = topics.topics.filter(item => !item.archived || item.slug === topic)
  if (!shown.length && !topic) return null
  return <div className="topic-filter" role="group" aria-label={t('Filter by topic')}>
    <button type="button" aria-pressed={!topic} onClick={() => onTopic(undefined)}>{t('All')}</button>
    {shown.map(item => <button key={item.slug} type="button" aria-pressed={topic === item.slug} title={item.title} onClick={() => onTopic(item.slug)}>{item.title}</button>)}
  </div>
}
