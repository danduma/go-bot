import assert from 'node:assert/strict'
import { test } from 'node:test'
import { handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'
import { appJobs, jobsCopy, jobSummary } from '../src/apps/jobs.ts'

const languages = ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']
const failing = { name: 'refresh', lastRunAt: '2026-12-25T08:00:00.000Z', nextRunAt: '2026-12-25T08:15:00.000Z', lastError: 'weather.example answered 500' }

test('the owner sees the run times and last error of the selected app', async () => {
  const paths: string[] = []
  const request: AppRequest = async <T>(path: string) => { paths.push(path); return { jobs: [failing] } as T }
  const [job] = await appJobs(request, 'one')
  assert.deepEqual(paths, ['/v1/apps/one/jobs'])
  const shown = jobSummary(job, 'en', 'UTC')
  // Which space stands before AM depends on the ICU version.
  assert.deepEqual(shown.times.map(line => line.replace(/\s/g, ' ')), ['Last run: Dec 25, 2026, 8:00 AM', 'Next run: Dec 25, 2026, 8:15 AM'])
  assert.equal(shown.error, 'Last error: weather.example answered 500')
  await assert.rejects(appJobs(async () => { throw Error('offline') }, 'one'))
})

test('a new job and one that cannot run say so, in every language', () => {
  assert.equal(new Set(languages.map(language => jobsCopy(language).none)).size, languages.length)
  for (const language of languages) {
    const copy = jobsCopy(language)
    assert.deepEqual(jobSummary({ name: 'new', nextRunAt: failing.nextRunAt }, language, 'UTC').times[0], copy.never)
    assert.equal(jobSummary({ name: 'new', nextRunAt: failing.nextRunAt }, language, 'UTC').error, undefined)
    assert.deepEqual(jobSummary({ name: 'broken', lastError: 'no script' }, language, 'UTC').times, [copy.never, copy.notPlanned])
    const shown = jobSummary(failing, language, 'UTC')
    assert.match(shown.times[0], /2026/); assert.match(shown.times[1], /15/)
    assert.ok(shown.error?.endsWith(failing.lastError))
    assert.doesNotMatch(shown.times.join() + shown.error, /[{}]/)
  }
})

test('a page cannot read the jobs', async () => {
  let asked = 0
  const request: AppRequest = async <T>() => { asked++; return {} as T }
  const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method: 'jobs', args: {} }, 'one', request)
  assert.ok(reply?.error)
  assert.equal(asked, 0)
})
