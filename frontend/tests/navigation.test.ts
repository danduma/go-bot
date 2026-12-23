import test from 'node:test'
import assert from 'node:assert/strict'
import { parseRoute, routePath, type AppRoute } from '../src/navigation/routes.ts'

test('workspace sections round-trip independently from settings tabs', () => {
  const id = 'c52edfb0-cc0b-4171-8524-8a3aa5edab71'
  const routes: AppRoute[] = [
    { section: 'chats' }, { section: 'chats', id },
    { section: 'teams', id: undefined }, { section: 'teams', id },
    { section: 'spaces', id: undefined }, { section: 'spaces', id },
    { section: 'tasks' }, { section: 'plugins' },
    ...(['models', 'web-search', 'image-generation', 'proactive', 'companion', 'connections', 'channels'] as const).map(tab => ({ section: 'settings' as const, tab })),
  ]
  for (const route of routes) assert.deepEqual(parseRoute(routePath(route)), route)
  assert.deepEqual(parseRoute('/settings/teams'), { section: 'chats' })
  assert.deepEqual(parseRoute('/teams/not-a-team-id'), { section: 'chats' })
  assert.deepEqual(parseRoute('/settings/image-generation', false), { section: 'settings', tab: 'models' })
})
