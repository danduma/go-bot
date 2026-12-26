import type { Schedule } from './schedules.ts'

export type DutyResult = { at: string; outcome: 'completed' | 'failed'; sessionId?: string; messageId?: string; seq?: number; text?: string; error?: string }
/** Work that Kami does in a topic without being asked each time. Its note on the Host is the truth. */
export type Duty = {
  path: string; topic: string; slug: string; title: string; when: string; schedule?: string; instructions: string
  paused: boolean; askFirst: boolean; scheduleId?: string; nextRun?: string; problem?: string; lastResult?: DutyResult
}
export type Topic = { slug: string; title: string; sessionId: string; path: string; archived: boolean; duties: Duty[]; /** In its lasting chat. */ unread?: number }
export type PlacedDuty = { topic: Topic; duty: Duty }

/** Archived topics too, since their tasks stay in the list. */
export const topicsPath = '/v1/topics?archived=true'
export const dutyURL = (duty: Duty) => '/v1/topics/' + encodeURIComponent(duty.topic) + '/duties/' + encodeURIComponent(duty.slug)

/** Where a task belongs. A duty rests as long as its topic is archived. */
export function taskPlace(task: Schedule, topics: Topic[]) {
  const topic = topics.find(topic => topic.slug === task.topic)
  return { topic, duty: topic?.duties.find(duty => duty.path === task.duty), title: topic?.title ?? task.topic, resting: Boolean(task.duty && topic?.archived) }
}

/** The duties that no task stands for: those that follow the news, and those whose times cannot be followed. */
export function unscheduledDuties(topics: Topic[], tasks: Schedule[]): PlacedDuty[] {
  const scheduled = new Set(tasks.map(task => task.duty))
  return topics.filter(topic => !topic.archived).flatMap(topic => topic.duties
    .filter(duty => !scheduled.has(duty.path) && (!duty.scheduleId || duty.problem)).map(duty => ({ topic, duty })))
}

/** What to say when changing a duty fails, from the server's error code. */
export function dutyProblem(code?: string) {
  return code === 'duty_not_found' ? 'This duty was removed.' : 'The duty could not be changed. Try again.'
}
