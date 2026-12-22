import type { AuthorizationAPI } from '../api/extensions'
export type ModelRequest = <T>(path: string, options?: RequestInit) => Promise<T>
export type AvailableModel = { slug: string; display_name: string }
// The first item is the default; the rest are the current service catalog,
// so changing the default keeps independently selected chat models available.
export const chatGPTModelSelection = (selected: string, catalog: AvailableModel[]) => [...new Set([selected, ...catalog.map(model => model.slug)])]
export const modelSettingsPath = '/v1/settings/models'
export const chatGPTStatuses = { not_connected: 'Not connected', connected: 'Connected', permission_required: 'ChatGPT plan permission is missing.', reauthorization_required: 'Sign in again to reconnect.' }
const endpoint = (id: string) => modelSettingsPath + '/endpoints/' + encodeURIComponent(id)
const attempt = (id: string) => modelSettingsPath + '/authorization/' + encodeURIComponent(id)
export const json = (method: string, value?: unknown): RequestInit => ({ method, ...(value === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) }) })
export function modelAuthorizationAPI(send: ModelRequest): AuthorizationAPI {
 return {
  list: signal => send(modelSettingsPath + '/authorization', { signal }),
  get: (id, signal) => send(attempt(id), { signal }),
  start: key => send(endpoint(key) + '/authorization', json('POST')),
  answer: (id, promptId, answer, decline) => send(attempt(id) + '/answer', json('POST', { promptId, answer, decline })),
  cancel: id => send(attempt(id) + '/cancel', json('POST')),
  cancelKey: key => send(endpoint(key) + '/authorization', json('DELETE')),
  disconnect: key => send(endpoint(key) + '/disconnect', json('POST')),
 }
}
export const availableModels = (send: ModelRequest, id: string) => send<{ models: AvailableModel[] }>(endpoint(id) + '/available-models')
export const saveChatGPT = (send: ModelRequest, id: string | undefined, value: { name?: string; models?: string[]; reasoningEffort?: string; planUsageNoticeAcknowledged?: boolean }) => send<{endpointId: string}>(id ? endpoint(id) : modelSettingsPath + '/endpoints', json(id ? 'PATCH' : 'POST', { ...value, authType: 'oauth', provider: 'openai-chatgpt' }))
