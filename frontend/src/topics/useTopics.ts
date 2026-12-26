import { createContext, useContext, useSyncExternalStore } from 'react'
import { TopicsManager } from './TopicsManager'

// Without a provider there are no topics: a page on its own still shows its chat.
export const TopicsContext = createContext(new TopicsManager(async () => { throw Error('Topics unavailable') }))

/** The account's topics and chats, kept up to date. */
export function useTopics() {
  const topics = useContext(TopicsContext)
  useSyncExternalStore(topics.subscribe, topics.snapshot, topics.snapshot)
  return topics
}
