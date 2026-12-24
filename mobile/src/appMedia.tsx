import { useEffect, useState } from 'react'
import { Alert, AppState, Modal, Text, View } from 'react-native'
import * as ImagePicker from 'expo-image-picker'
import * as DocumentPicker from 'expo-document-picker'
import { manipulateAsync, SaveFormat } from 'expo-image-manipulator'
import { Directory, File, Paths, UploadType } from 'expo-file-system'
import * as Sharing from 'expo-sharing'
import { useVideoPlayer, VideoView } from 'expo-video'
import { sha256 } from 'js-sha256'
import type { Controller } from './api'
import { Button, ink } from './ui'
import { useLocale } from './locale'
import { ImageViewer } from './ImageViewer'
import { mediaProgress, mediaError, assetPath, type AppAsset, type AppMediaTransport, type MediaProgress, type Thumbnail } from '../../frontend/src/apps/media'

export class MobileAppMedia implements AppMediaTransport {
  query: string
  translate?: (key: string) => string
  private root: Directory
  private flights = new Map<string, Promise<Thumbnail>>()
  viewer?: { appId: string; asset: AppAsset }
  private listeners = new Set<() => void>()
  constructor(private api: Controller) {
    this.query = new URLSearchParams({ inline: '1', access: api.session.appAccess }).toString()
    this.root = new Directory(Paths.cache, 'app-media', sha256(api.profile.server + '/' + api.profile.account))
  }
  async remove(id: string) {
    await Promise.allSettled([...this.flights.entries()].filter(([key]) => key.startsWith(id + '-')).map(([, flight]) => flight))
    if (this.root.exists) for (const entry of this.root.list()) if (entry.name.startsWith(id + '-')) entry.delete()
    if (this.viewer?.appId === id) { this.viewer = undefined; this.listeners.forEach(fn => fn()) }
  }
  private t(key: string) { return this.translate?.(key) ?? key }
  baseURL(id: string) { return this.api.profile.server + '/v1/apps/' + encodeURIComponent(id) + '/assets/' }
  url(id: string, key: string, variant = 'original') { return this.baseURL(id) + encodeURIComponent(key) + '/content?' + this.query + '&variant=' + variant }
  get(id: string, key: string) { return this.api.request<AppAsset>(assetPath(id, key)) }
  retry(id: string, key: string) { return this.api.request<AppAsset>(assetPath(id, key) + '/retry', { method: 'POST' }) }
  thumbnail(id: string, key: string): Promise<Thumbnail> {
    const cacheKey = id + '-' + key, existing = this.flights.get(cacheKey); if (existing) return existing
    const promise = (async () => {
      this.root.create({ intermediates: true, idempotent: true })
      const file = new File(this.root, cacheKey + '.jpg')
      if (file.exists) return { url: 'data:image/jpeg;base64,' + await file.base64() }
      const asset = await this.get(id, key)
      if (!asset.hasThumbnail && asset.mime !== 'image/svg+xml') return { processing: asset.status === 'processing' }
      if (asset.mime === 'image/svg+xml') return { url: this.url(id, key, 'thumbnail') }
      const temp = new File(this.root, cacheKey + '.part')
      try {
        await File.downloadFileAsync(this.url(id, key, 'thumbnail'), temp, { headers: this.api.headers, idempotent: true })
        temp.move(file)
        if (file.size > 512 * 1024) { file.delete(); return { url: this.url(id, key, 'thumbnail') } }
        return { url: 'data:image/jpeg;base64,' + await file.base64() }
      } finally {
        // File.move mutates temp.uri; reconstruct the old path before cleaning it.
        const partial = new File(this.root, cacheKey + '.part')
        if (partial.exists) partial.delete()
      }
    })()
    this.flights.set(cacheKey, promise); void promise.finally(() => this.flights.delete(cacheKey)).catch(() => {})
    return promise
  }
  async pick(id: string, kind: string, _file: unknown, signal: AbortSignal, progress: (p: MediaProgress) => void): Promise<{ assetId: string } | null> {
    let uri: string, name: string, type: string
    if (kind === 'image' || kind === 'video') {
      const selected = await ImagePicker.launchImageLibraryAsync({ mediaTypes: kind === 'image' ? ['images'] : ['videos'], quality: 1 })
      if (selected.canceled) return null
      const asset = selected.assets[0]; uri = asset.uri; name = asset.fileName ?? uri.split('/').at(-1) ?? 'media'; type = asset.mimeType ?? 'application/octet-stream'
      if (kind === 'image' && !['image/jpeg', 'image/png', 'image/webp', 'image/gif'].includes(type)) {
        const converted = await manipulateAsync(uri, [], { format: SaveFormat.JPEG, compress: .95 })
        uri = converted.uri; name = name.replace(/\.[^.]+$/, '') + '.jpg'; type = 'image/jpeg'
      }
    } else {
      const selected = await DocumentPicker.getDocumentAsync({ copyToCacheDirectory: true })
      if (selected.canceled) return null
      const asset = selected.assets[0]; uri = asset.uri; name = asset.name; type = asset.mimeType ?? 'application/octet-stream'
    }
    const file = new File(uri), caps = await this.api.request<{ maxFileBytes: number; maxImageBytes: number }>('/v1/apps/media-capabilities')
    if (file.size > (type.startsWith('image/') ? caps.maxImageBytes : caps.maxFileBytes)) throw Error('app_media_too_large')
    while (!signal.aborted) {
      try {
        const task = file.createUploadTask(this.api.profile.server + '/v1/apps/' + encodeURIComponent(id) + '/assets?name=' + encodeURIComponent(name), {
          uploadType: UploadType.MULTIPART, fieldName: 'file', mimeType: type,
          headers: this.api.headers, signal, sessionType: 'foreground',
          onProgress: value => progress(mediaProgress(value.bytesSent, value.totalBytes)),
        })
        let asset: AppAsset
        try {
          const response = await task.uploadAsync()
          const value = JSON.parse(response.body)
          if (response.status < 200 || response.status >= 300) throw Error(value.error ?? 'app_media_upload_failed')
          asset = value
        } finally { task.release() }
        return { assetId: asset.id }
      } catch (error) {
        if (signal.aborted || (error as Error).name === 'AbortError') return null
        const retry = await new Promise<boolean>(resolve => Alert.alert(this.t(mediaError(error)), this.t('Upload failed. Retry?'), [{ text: this.t('Cancel'), style: 'cancel', onPress: () => resolve(false) }, { text: this.t('Retry'), onPress: () => resolve(true) }], { onDismiss: () => resolve(false), cancelable: true }))
        if (!retry) throw error
      }
    }
    return null
  }
  subscribe(listener: () => void) { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  close() { this.viewer = undefined; this.listeners.forEach(fn => fn()) }
  async open(id: string, key: string) { const asset = await this.get(id, key); if (!/^(image|video)\//.test(asset.mime)) return this.download(id, key); this.viewer = { appId: id, asset }; this.listeners.forEach(fn => fn()) }
  private async save(url: string, name: string) {
    this.root.create({ intermediates: true, idempotent: true })
    const file = new File(this.root, name.replace(/[/\\]/g, '_'))
    await File.downloadFileAsync(url, file, { headers: this.api.headers, idempotent: true })
    if (await Sharing.isAvailableAsync()) await Sharing.shareAsync(file.uri)
  }
  async download(id: string, key: string) { const asset = await this.get(id, key); await this.save(this.url(id, key), key + '-' + asset.name) }
}
function Video({ uri }: { uri: string }) {
  const player = useVideoPlayer(uri)
  useEffect(() => { const listener = AppState.addEventListener('change', state => { if (state !== 'active') player.pause() }); return () => listener.remove() }, [player])
  return <VideoView player={player} nativeControls style={{ flex: 1 }} contentFit="contain" />
}
export function AppMediaViewer({ media }: { media: MobileAppMedia }) {
  const [, update] = useState(0), { t } = useLocale()
  useEffect(() => media.subscribe(() => update(value => value + 1)), [media])
  const view = media.viewer
  if (view?.asset.mime.startsWith('image/')) return <ImageViewer key={view.asset.id}
    preview={{ uri: media.url(view.appId, view.asset.id), name: view.asset.name, mimeType: view.asset.mime, headers: {} }} close={() => media.close()} />
  return <Modal visible={!!view} animationType="fade" onRequestClose={() => media.close()} supportedOrientations={['portrait', 'landscape']}>
    <View style={{ flex: 1, backgroundColor: '#fff', paddingTop: 54, paddingBottom: 24, paddingHorizontal: 16 }}>
      <Button label={t('关闭')} onPress={() => media.close()} />
      {view && <><Text style={{ color: ink, marginVertical: 12 }}>{view.asset.name}</Text><Video uri={media.url(view.appId, view.asset.id, 'playback')} /></>}
    </View>
  </Modal>
}
