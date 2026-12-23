import { distinctLooks, keepLook } from '../bots/looks.ts'
import type { Bot, TeamRequest } from './types'

export type BotDefinition = {
  id: string
  name: string
  title: string
  identity: string
  avatarId?: string
}
export type TeamDefinition = {
  id: string
  name: string
  instructions: string
  botDefinitionIds: string[]
}
export type DefinitionCatalog = {
  bots: BotDefinition[]
  teams: TeamDefinition[]
}
export type BotDraft = Omit<BotDefinition, 'id'> & { id?: string }
export type TeamDefinitionDraft = Omit<TeamDefinition, 'id'> & {
  id?: string
  newBots: BotDefinition[]
}
export type MemberDraft = BotDraft & {
  engineRef: string
  originDefinitionId?: string
}
export const definitionPath = '/v1/teams/definitions'
export const isBuiltin = (id?: string) => Boolean(id?.startsWith('builtin:'))
export const emptyBot = (): BotDraft => ({ name: '', title: '', identity: '' })
export const emptyTeamDefinition = (): TeamDefinitionDraft => ({
  name: '',
  instructions: '',
  botDefinitionIds: [],
  newBots: [],
})
export function definitionMember(
  b: BotDefinition,
  engineRef: string,
): MemberDraft {
  return {
    name: b.name,
    title: b.title,
    identity: b.identity,
    avatarId: keepLook(b).avatarId,
    engineRef,
    originDefinitionId: b.id,
  }
}
export function instanceBody(b: MemberDraft) {
  return {
    name: b.name,
    title: b.title,
    identity: b.identity,
    avatarId: keepLook(b).avatarId,
    engineRef: b.engineRef,
    originDefinitionId: b.originDefinitionId,
  }
}
export function resolveTeamDefinition(
  t: TeamDefinition,
  catalog: DefinitionCatalog,
  engineRef: string,
) {
  const names = new Set<string>()
  return distinctLooks(t.botDefinitionIds.map((id) => {
    const b = catalog.bots.find((row) => row.id === id)
    if (!b)
      throw new Error(
        'A member definition is missing. Reload the definition library.',
      )
    const member = definitionMember(b, engineRef),
      base = member.name
    let suffix = 2
    while (names.has(member.name.trim().toLowerCase()))
      member.name = base + ' ' + suffix++
    names.add(member.name.trim().toLowerCase())
    return member
  }))
}
export function botReferences(catalog: DefinitionCatalog, id: string) {
  return catalog.teams.filter((row) => row.botDefinitionIds.includes(id))
}
export function copyBotDefinition(b: BotDefinition | Bot): BotDraft {
  return {
    name: b.name,
    title: b.title,
    identity: b.identity,
    avatarId: keepLook(b).avatarId,
  }
}
export async function saveBotDefinition(
  request: TeamRequest,
  draft: BotDraft,
): Promise<BotDefinition> {
  return request(
    definitionPath +
      '/bots' +
      (draft.id ? '/' + encodeURIComponent(draft.id) : ''),
    json(draft.id ? 'PUT' : 'POST', keepLook(draft)),
  )
}
export async function saveTeamDefinition(
  request: TeamRequest,
  draft: TeamDefinitionDraft,
): Promise<TeamDefinition> {
  const { newBots, ...team } = draft
  return request(
    definitionPath +
      '/teams' +
      (team.id ? '/' + encodeURIComponent(team.id) : ''),
    json(team.id ? 'PUT' : 'POST', { team, newBots }),
  )
}
function json(method: string, body: unknown): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  }
}
export const definitionError = (err: unknown) =>
  err instanceof Error ? err.message : 'Could not save the definition.'

// Using a definition creates runtime data only. It never writes the reusable
// library, whether the selected definition is built in or user defined.
export async function createDefinedTeam(
  request: TeamRequest,
  definition: TeamDefinition,
  catalog: DefinitionCatalog,
  engineRef: string,
) {
  if (!engineRef) throw new Error('Choose an available execution engine.')
  return request<{ team: import('./types').Team }>(
    '/v1/teams',
    json('POST', {
      name: definition.name,
      instructions: definition.instructions,
      originDefinitionId: definition.id,
      bots: resolveTeamDefinition(definition, catalog, engineRef).map(
        instanceBody,
      ),
    }),
  )
}
export async function addDefinedBot(
  request: TeamRequest,
  teamId: string,
  definition: BotDefinition,
  engineRef: string,
  name = definition.name,
) {
  if (!teamId) throw new Error('Choose a team first.')
  if (!engineRef) throw new Error('Choose an available execution engine.')
  return request<Bot>(
    '/v1/teams/' + encodeURIComponent(teamId) + '/bots',
    json(
      'POST',
      instanceBody({ ...definitionMember(definition, engineRef), name }),
    ),
  )
}
