import test from 'node:test'
import assert from 'node:assert/strict'
import { parseRoute, routePath, type AppRoute } from '../src/navigation/routes.ts'

test('workspace sections round-trip independently from settings tabs', () => {
  const id = 'c52edfb0-cc0b-4171-8524-8a3aa5edab71'
  const routes: AppRoute[] = [
    { section: 'chats' }, { section: 'chats', id },
    { section: 'apps', id: undefined }, { section: 'apps', id },
    { section: 'tasks' }, { section: 'plugins' }, { section: 'settings', tab: 'connections', mail: true },
    ...(['speech', 'models', 'web-search', 'image-generation', 'proactive', 'companion', 'connections', 'channels', 'agents', 'phone', 'language'] as const).map(tab => ({ section: 'settings' as const, tab })),
  ]
  for (const route of routes) assert.deepEqual(parseRoute(routePath(route)), route)
  assert.deepEqual(parseRoute('/teams'), { section: 'chats' })
  assert.deepEqual(parseRoute('/settings/image-generation', false), { section: 'settings', tab: 'models' })
})
