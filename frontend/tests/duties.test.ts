import test from 'node:test'
import assert from 'node:assert/strict'
import { dutyProblem, taskPlace, unscheduledDuties, type Duty, type Topic } from '../src/tasks/duties.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import type { Schedule } from '../src/tasks/schedules.ts'

const duty = (slug: string, more: Partial<Duty> = {}): Duty => ({ path: `topics/work/duties/${slug}.md`, topic: 'work', slug, title: slug, when: 'schedule', instructions: 'Do it.', paused: false, askFirst: false, scheduleId: slug, ...more })
const topic = (duties: Duty[], more: Partial<Topic> = {}): Topic => ({ slug: 'work', title: 'Work', sessionId: 'chat', path: 'topics/work/topic.md', archived: false, duties, ...more })
const task = (id: string, more: Partial<Schedule> = {}): Schedule => ({ record: { id, title: id, prompt: '', kind: 'rrule', scheduledAt: '' }, status: 'active', ...more })

test('duties that no task stands for are listed: those on news and those whose times cannot be followed', () => {
  const posts = duty('posts'), mail = duty('mail', { when: 'news', scheduleId: undefined }), broken = duty('broken', { problem: 'x-schedule is missing.' })
  const tasks = [task('posts', { duty: posts.path, topic: 'work' })]
  assert.deepEqual(unscheduledDuties([topic([posts, mail, broken])], tasks).map(row => row.duty.slug), ['mail', 'broken'])
  // A broken duty that still has its task is shown there, with its problem.
  assert.deepEqual(unscheduledDuties([topic([broken])], [task('broken', { duty: broken.path })]), [])
  // Its task is only on the way: the two lists are read one after the other.
  assert.deepEqual(unscheduledDuties([topic([posts])], []), [])
  assert.deepEqual(unscheduledDuties([topic([mail], { archived: true })], []), [])
})

test('a task is shown with its topic, its duty, and whether the topic is archived', () => {
  const posts = duty('posts'), work = topic([posts])
  assert.deepEqual(taskPlace(task('posts', { duty: posts.path, topic: 'work' }), [work]), { topic: work, duty: posts, title: 'Work', resting: false })
  assert.equal(taskPlace(task('posts', { duty: posts.path, topic: 'work' }), [{ ...work, archived: true }]).resting, true)
  // A plain task in an archived topic is no duty and still runs.
  assert.equal(taskPlace(task('other', { topic: 'work' }), [{ ...work, archived: true }]).resting, false)
  assert.equal(taskPlace(task('other', { topic: 'gone' }), [work]).title, 'gone')
  assert.equal(taskPlace(task('plain'), [work]).title, undefined)
})

test('a removed duty is told apart from a failed change', () => {
  assert.equal(dutyProblem('duty_not_found'), 'This duty was removed.')
  assert.equal(dutyProblem(), 'The duty could not be changed. Try again.')
})

test('a change of a topic or its duties asks for the topics again', () => {
  const cache = new TranscriptCache()
  let changes = 0
  cache.subscribe('@topics', () => { changes++ })
  cache.receive({ type: 'topics.changed', data: { slug: 'work' } })
  cache.receive({ type: 'schedule/changed', data: {} })
  assert.equal(changes, 1)
})
