import test from 'node:test'
import assert from 'node:assert/strict'
import { TeamEventCache } from '../src/team/events.ts'
import { HostConnection } from '../src/chat/hostConnection.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import type { TeamEvent } from '../src/team/types.ts'

test('one Host connection receives Team events while pages are absent and replays local live data on return', async () => {
  const events = new TeamEventCache(), transcripts = new TranscriptCache()
  let connections = 0, receive: (kind: string, data: unknown) => void = () => {}
  const connection = new HostConnection(transcripts, async (_cursors, signal, opened, callback) => {
    connections++; receive = callback; opened()
    await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }))
  }, undefined, value => events.receive(value))
  connection.start()
  receive('host', { type: 'team.event', data: { type: 'resync' } })
  const first = new AbortController(), seen: TeamEvent[] = []
  const watching = events.watch('team-a', first.signal, event => seen.push(event))
  receive('host', { type: 'team.event', data: { type: 'live', teamId: 'team-a', runId: 'run', live: { type: 'text.delta', text: 'first ' } } })
  first.abort(); await watching
  receive('host', { type: 'team.event', data: { type: 'live', teamId: 'team-a', runId: 'run', live: { type: 'text.delta', text: 'background' } } })
  const second = new AbortController(), replayed: TeamEvent[] = []
  const next = events.watch('team-a', second.signal, event => replayed.push(event))
  assert.equal(connections, 1)
  assert.equal(seen.filter(event => event.type === 'live').length, 1)
  assert.equal(replayed.find(event => event.live?.type === 'text.delta')?.live?.text, 'first background')
  receive('host', { type: 'team.event', data: { type: 'changed', teamId: 'team-b', txSeq: '3' } })
  assert.equal(replayed.some(event => event.teamId === 'team-b'), false)
  receive('host', { type: 'team.event', data: { type: 'resync' } })
  second.abort(); await next
  const third = new AbortController(), afterReconnect: TeamEvent[] = []
  const last = events.watch('team-a', third.signal, event => afterReconnect.push(event))
  assert.equal(afterReconnect.some(event => event.type === 'live'), false, 'reconnect discards incomplete transient data')
  third.abort(); await last; connection.stop()
})

test('execution notifications reach current listeners but never replay on page reopen', async () => {
  const events = new TeamEventCache(), first = new AbortController(), seen: TeamEvent[] = []
  const watch = events.watch('team-a', first.signal, event => seen.push(event))
  events.receive({type:'execution.notice',teamId:'team-a',conversationId:'group',runId:'run',botId:'coordinator',status:'failed',failure:{code:'model_unavailable',message:'Model unavailable'}})
  assert.equal(seen.filter(event=>event.type==='execution.notice').length,1)
  first.abort();await watch
  const second = new AbortController(), reopened:TeamEvent[]=[]
  const next=events.watch('team-a',second.signal,event=>reopened.push(event))
  assert.equal(reopened.some(event=>event.type==='execution.notice'),false)
  second.abort();await next
})
