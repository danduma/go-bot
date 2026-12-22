import { getProactiveSettings, request, saveProactiveSettings } from '../api/controller'
import { boardApi, mediaPath } from './board'
import type { BoardClient } from './Pages'

export function boardClient(userId: string): BoardClient {
  return {
    calls: boardApi((path, init) => request(path, init, userId)),
    proactive: { enabled: async () => (await getProactiveSettings(userId)).enabled, turnOn: () => saveProactiveSettings(userId, true) },
    media: (id, thumbnail) => mediaPath(id, thumbnail) + (thumbnail ? '&' : '?') + 'userId=' + encodeURIComponent(userId),
  }
}
