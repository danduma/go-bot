import { test } from 'node:test'
import assert from 'node:assert/strict'
import { encode } from '../src/bots/bits.ts'
import { botLook } from '../src/bots/looks.ts'
import { definitionMember, instanceBody, resolveTeamDefinition, saveTeamDefinition } from '../src/team/definitions.ts'

const bot = { id: 'builtin:backend', name: 'Lin', title: 'Backend engineer', identity: 'Build services.' }
test('definition resolution copies identities and assigns distinct instance names', () => {
  const team = { id: 'builtin:engineering', name: 'Engineering', instructions: 'Ship safely.', botDefinitionIds: [bot.id, bot.id] }
  const members = resolveTeamDefinition(team, { bots: [bot], teams: [team] }, 'host')
  assert.deepEqual(members.map(b => b.name), ['Lin', 'Lin 2'])
  members[0].identity = 'An instance edit'
  assert.equal(bot.identity, 'Build services.')
  assert.deepEqual(instanceBody(definitionMember(bot, 'host')), { name: 'Lin', title: 'Backend engineer', identity: 'Build services.', avatarId: encode(botLook(bot)), engineRef: 'host', originDefinitionId: bot.id })
  assert.throws(() => resolveTeamDefinition(team, { bots: [], teams: [] }, 'host'), /missing/)
})
test('nested Team and Bot definitions are sent as one library mutation without engine data', async () => {
  let sent: any
  const request = async <T,>(path: string, options?: RequestInit): Promise<T> => { sent = { path, method: options?.method, body: JSON.parse(String(options?.body)) }; return sent.body.team as T }
  await saveTeamDefinition(request, { name: 'My team', instructions: '', botDefinitionIds: ['user:one'], newBots: [{ ...bot, id: 'user:one' }] })
  assert.equal(sent.path, '/v1/teams/definitions/teams')
  assert.equal(sent.method, 'POST')
  assert.equal(sent.body.newBots[0].id, sent.body.team.botDefinitionIds[0])
  assert.equal('newBots' in sent.body.team, false)
  assert.equal('engineRef' in sent.body.newBots[0], false)
})

test('using built-in definitions creates runtime records without copying or editing the library', async () => {
  const { createDefinedTeam, addDefinedBot } = await import('../src/team/definitions.ts')
  const calls: { path: string; method?: string; body: any }[] = []
  const request = async <T,>(path: string, options?: RequestInit): Promise<T> => {
    calls.push({ path, method: options?.method, body: JSON.parse(String(options?.body)) })
    return { team: { id: 'created-team' } } as T
  }
  const team = { id: 'builtin:engineering', name: 'Engineering', instructions: 'Ship safely.', botDefinitionIds: [bot.id] }
  const created = await createDefinedTeam(request, team, { bots: [bot], teams: [team] }, 'host')
  assert.equal(created.team.id, 'created-team')
  assert.equal(calls[0].path, '/v1/teams')
  assert.equal(calls[0].body.originDefinitionId, team.id)
  assert.equal(calls[0].body.bots[0].title, bot.title)
  await addDefinedBot(request, 'existing-team', bot, 'host', 'Lin 2')
  assert.equal(calls[1].path, '/v1/teams/existing-team/bots')
  assert.equal(calls[1].body.name, 'Lin 2')
  assert.equal(calls[1].body.originDefinitionId, bot.id)
  assert.equal(calls.every(call => !call.path.includes('/definitions')), true)
  assert.equal(bot.name, 'Lin')
  await assert.rejects(() => addDefinedBot(request, '', bot, 'host'), /Choose a team/)
})
