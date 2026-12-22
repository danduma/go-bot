import test from 'node:test'
import assert from 'node:assert/strict'
import { activeEffort } from '../src/settings/effort.ts'
import type { ModelSettings } from '../src/api/controller.ts'

const endpoint = { name: 'ChatGPT', baseUrl: 'https://api.openai.com/v1', hasApiKey: false, models: ['model'] }
const settings: ModelSettings = { defaultReasoningEffort: 'low', defaultEndpointId: 'plain', endpoints: {
  plain: endpoint, tuned: { ...endpoint, reasoningEffort: 'medium' }, anthropic: { ...endpoint, protocol: 'anthropic_messages' },
} }
test('effort resolves from the chat, then the endpoint, then the deployment', () => {
  assert.equal(activeEffort(settings, { endpointId: 'tuned', modelId: 'model', reasoningEffort: 'high' }), 'high')
  assert.equal(activeEffort(settings, { endpointId: 'tuned', modelId: 'model' }), 'medium')
  assert.equal(activeEffort(settings, { endpointId: 'plain', modelId: 'model' }), 'low')
})
test('endpoints without an effort parameter offer no effort', () => {
  assert.equal(activeEffort(settings, { endpointId: 'anthropic', modelId: 'model' }), undefined)
  assert.equal(activeEffort(settings, undefined), undefined)
})
