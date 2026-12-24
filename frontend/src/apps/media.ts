import type { AppRequest } from './bridge'
export type AppAsset = { id: string; appId: string; name: string; mime: string; bytes: number; width: number; height: number; durationMs: number; status: 'processing' | 'ready' | 'failed'; error?: string; hasThumbnail: boolean; hasPlayback: boolean }
export type MediaProgress = { loaded: number; total: number }
// Expo's native Int64 event counters can arrive as bigint despite the declared number type.
export const mediaProgress = (loaded: number | bigint, total: number | bigint): MediaProgress => ({ loaded: Number(loaded), total: Number(total) })
export type Thumbnail = { url?: string; processing?: boolean }
export interface AppMediaTransport {
  remove?(appId: string): Promise<void>
  translate?: (key: string) => string
  baseURL(appId: string): string
  query: string
  get(appId: string, assetId: string): Promise<AppAsset>
  retry(appId: string, assetId: string): Promise<AppAsset>
  thumbnail(appId: string, assetId: string): Promise<Thumbnail>
  pick(appId: string, kind: string, file: unknown, signal: AbortSignal, progress: (value: MediaProgress) => void): Promise<{ assetId: string } | null>
  open(appId: string, assetId: string): Promise<void>
  download(appId: string, assetId: string): Promise<void>
}
export const assetPath = (app: string, asset: string) => '/v1/apps/' + encodeURIComponent(app) + '/assets/' + encodeURIComponent(asset)
export function mediaError(error: unknown) {
  const code = (error as { code?: string; message?: string })?.code || (error as Error)?.message
  const messages: Record<string, string> = {
    app_media_too_large: 'The file is too large.',
    app_media_storage_full: 'The Host has no space left for this file.',
    app_media_invalid: 'This file could not be uploaded.',
  }
  return messages[code ?? ''] || 'File unavailable.'
}
