import test from 'node:test'
import assert from 'node:assert/strict'
import { parseRoute, routePath, type AppRoute } from '../src/navigation/routes.ts'
import { settingsGroups, settingsPage } from '../src/settings/groups.ts'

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

test('every page of the settings is in one group, and old addresses still lead somewhere', () => {
  const pages = settingsGroups.flatMap(group => group.pages.map(page => page.id))
  assert.equal(settingsGroups.length, 5)
  assert.equal(new Set(pages).size, pages.length)
  for (const page of pages) assert.equal(settingsPage(parseRoute(page === 'memory' || page === 'plugins' ? '/' + page : '/settings/' + page)), page)
  assert.equal(settingsPage(parseRoute('/apps')), undefined)
  assert.deepEqual(parseRoute('/ideas'), { section: 'board', page: 'feed' })
  assert.deepEqual(parseRoute('/library'), { section: 'board', page: 'library' })
})
