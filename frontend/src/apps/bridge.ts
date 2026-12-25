import { mediaDocument, type AppMediaConfig } from './documentMedia.ts'
import { mediaError, type AppMediaTransport, type MediaProgress } from './media.ts'
export type AppRequest = <T>(path: string, options?: RequestInit) => Promise<T>
export type AppType = 'dashboard' | 'travel' | 'shopping' | 'reading' | 'work' | 'finance' | 'health' | 'game' | 'other'
export type AppRow = {
  id: string
  title: string
  type: AppType
  projectPath: string
  published: boolean
  pinned: boolean
  updatedAt: string
  /** The published build, which its files are loaded from. A draft has none. */
  build?: string
  /** Rises with every save of the app's data. */
  position?: number
}
export const appPath = (id: string) => '/v1/apps/' + encodeURIComponent(id)
const write = (method: string, body: unknown): RequestInit => {
  const raw = JSON.stringify(body)
  return { method, headers: { 'Content-Type': 'application/json' }, body: raw }
}
export async function handleAppMessage(raw: unknown, id: string, request: AppRequest, readOnly = false, media?: { transport: AppMediaTransport; signal: AbortSignal; progress: (p: MediaProgress) => void }) {
  const m = raw as { channel?: string; id?: string; method?: string; args?: Record<string, unknown> } | null
  if (!m || m.channel !== 'kami-app' || typeof m.id !== 'string' || m.id.length > 64) return
  const reply: { channel: string; id: string; value?: unknown; error?: string; code?: string } = {
    channel: 'kami-app-result',
    id: m.id
  }
  try {
    const a = m.args ?? {},
      base = appPath(id)
    if (readOnly && !['data.read', 'state.read', 'assets.get', 'assets.thumbnail'].includes(m.method ?? ''))
      throw Error('Read-only preview')
    switch (m.method) {
      case 'assets.get':
      case 'assets.thumbnail':
      case 'assets.retry':
      case 'assets.open':
      case 'assets.download':
      case 'assets.pick': {
        if (!media) throw Error('Media unavailable')
        const key = typeof a.assetId === 'string' ? a.assetId : ''
        switch (m.method) {
          case 'assets.get': reply.value = await media.transport.get(id, key); break
          case 'assets.thumbnail': reply.value = await media.transport.thumbnail(id, key); break
          case 'assets.retry': reply.value = await media.transport.retry(id, key); break
          case 'assets.open': await media.transport.open(id, key); reply.value = null; break
          case 'assets.download': await media.transport.download(id, key); reply.value = null; break
          case 'assets.pick': reply.value = await media.transport.pick(id, String(a.kind ?? 'file'), a.file, media.signal, media.progress); break
        }
        break
      }
      case 'data.read':
        reply.value = await request(base + '/data')
        break
      case 'data.write':
        if (!a.value || typeof a.value !== 'object' || Array.isArray(a.value)) throw Error('Invalid data')
        reply.value = await request(base + '/data', write('PUT', { value: a.value, revision: a.revision ?? 0 }))
        break
      case 'state.read':
        reply.value = await request(base + '/state')
        break
      default:
        throw Error('Unsupported operation')
    }
  } catch (error) {
    if (m.method?.startsWith('assets.') && (!readOnly || ['assets.get', 'assets.thumbnail'].includes(m.method))) {
      if ((error as Error)?.name === 'AbortError') { reply.value = null; return reply }
      reply.code = (error as {code?: string})?.code || (error as Error)?.message || 'request_failed'
      reply.error = media?.transport.translate?.(mediaError(error)) ?? mediaError(error)
      return reply
    }
    const conflict = !readOnly && m.method === 'data.write' && (error as { status?: number })?.status === 409
    reply.code = readOnly ? 'read_only' : conflict ? 'data_changed' : 'request_failed'
    reply.error = readOnly ? 'Preview is read-only. Publish before saving.' : conflict ? 'App data changed. Read the latest data and merge your changes before saving again.' : 'App request failed. Please retry.'
  }
  return reply
}
export function frameDocument(html: string, config?: AppMediaConfig) {
  const document = mediaDocument(html, config).replace(
    /<script>([\s\S]*?)<\/script>/g,
    (_, script: string) =>
      '<script src="data:text/javascript;charset=utf-8,' + encodeURIComponent(script.replace(/<\\\//g, '</')) + '"></script>'
  )
  return { document, dispose: () => {} }
}

export type AppPresentation = { id: string }
