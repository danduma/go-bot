import { mediaError, assetPath, type SpaceAsset, type SpaceMediaTransport, type MediaProgress, type Thumbnail } from './media.ts'
import type { SpaceRequest } from './bridge'

export class BrowserSpaceMedia implements SpaceMediaTransport {
  translate?: (key: string) => string
  query: string
  private flights = new Map<string, Promise<Thumbnail>>()
  private db?: Promise<IDBDatabase>
  constructor(private scope: string, private userId: string, private request: SpaceRequest, private origin = location.protocol + '//' + location.host) {
    this.query = new URLSearchParams({ inline: '1', userId }).toString()
  }
  async remove(id: string) {
    const prefix = this.scope + '/' + id + '/'
    await Promise.allSettled([...this.flights.entries()].filter(([key]) => key.startsWith(prefix)).map(([, flight]) => flight))
    const db = await this.database()
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction('thumbnails', 'readwrite')
      const req = tx.objectStore('thumbnails').openCursor(IDBKeyRange.bound(prefix, prefix + '\uffff'))
      req.onsuccess = () => { const cursor = req.result; if (cursor) { cursor.delete(); cursor.continue() } }
      tx.oncomplete = () => resolve(); tx.onerror = () => reject(tx.error)
    })
  }
  baseURL(id: string) { return this.origin + '/v1/spaces/' + encodeURIComponent(id) + '/assets/' }
  private url(id: string, key: string, variant = 'original') { return this.baseURL(id) + encodeURIComponent(key) + '/content?' + this.query + '&variant=' + variant }
  get(id: string, key: string) { return this.request<SpaceAsset>(assetPath(id, key)) }
  retry(id: string, key: string) { return this.request<SpaceAsset>(assetPath(id, key) + '/retry', { method: 'POST' }) }
  private database() {
    return this.db ??= new Promise<IDBDatabase>((resolve, reject) => {
      const open = indexedDB.open('kami-space-media', 1)
      open.onupgradeneeded = () => open.result.createObjectStore('thumbnails')
      open.onsuccess = () => resolve(open.result); open.onerror = () => reject(open.error)
    })
  }
  private async cached(key: string, value?: string): Promise<string | undefined> {
    const db = await this.database()
    return new Promise((resolve, reject) => {
      const tx = db.transaction('thumbnails', value ? 'readwrite' : 'readonly')
      const req = value ? tx.objectStore('thumbnails').put(value, key) : tx.objectStore('thumbnails').get(key)
      tx.oncomplete = () => resolve(value ?? req.result); tx.onerror = () => reject(tx.error)
    })
  }
  thumbnail(id: string, key: string): Promise<Thumbnail> {
    const cacheKey = this.scope + '/' + id + '/' + key
    const existing = this.flights.get(cacheKey); if (existing) return existing
    const promise = (async () => {
      const cached = await this.cached(cacheKey).catch(() => undefined)
      if (cached) return { url: cached }
      const asset = await this.get(id, key)
      if (!asset.hasThumbnail && asset.mime !== 'image/svg+xml') return { processing: asset.status === 'processing' }
      const response = await fetch(this.url(id, key, 'thumbnail'), { headers: { 'X-User-ID': this.userId } })
      if (!response.ok) throw Error('File unavailable.')
      const blob = await response.blob()
      if (blob.size > 512 * 1024) return { url: this.url(id, key, 'thumbnail') }
      const value = await new Promise<string>((resolve, reject) => { const reader = new FileReader(); reader.onload = () => resolve(String(reader.result)); reader.onerror = reject; reader.readAsDataURL(blob) })
      await this.cached(cacheKey, value).catch(() => {})
      return { url: value }
    })()
    this.flights.set(cacheKey, promise); void promise.finally(() => this.flights.delete(cacheKey)).catch(() => {})
    return promise
  }
  async pick(id: string, _kind: string, file: unknown, signal: AbortSignal, progress: (p: MediaProgress) => void): Promise<{ assetId: string } | null> {
    if (!(file instanceof File)) {
      file = await new Promise<File | null>((resolve, reject) => {
        const input = document.createElement('input'); input.type = 'file'; input.hidden = true
        input.accept = _kind === 'image' ? 'image/*' : _kind === 'video' ? 'video/*' : ''
        const abort = () => { input.remove(); reject(new DOMException('Cancelled', 'AbortError')) }
        const finish = (file: File | null) => { input.remove(); signal.removeEventListener('abort', abort); resolve(file) }
        input.onchange = () => finish(input.files?.[0] ?? null)
        input.oncancel = () => finish(null)
        signal.addEventListener('abort', abort, { once: true })
        document.body.append(input)
        if (signal.aborted) abort(); else input.click()
      })
    }
    if (!file) return null
    if (!(file instanceof File)) throw Error('space_media_invalid')
    const selected = file
    const caps = await this.request<{ maxFileBytes: number; maxImageBytes: number }>('/v1/spaces/media-capabilities')
    if (selected.size > (selected.type.startsWith('image/') ? caps.maxImageBytes : caps.maxFileBytes)) throw Error('space_media_too_large')
    const upload = () => new Promise<SpaceAsset>((resolve, reject) => {
      const xhr = new XMLHttpRequest(), form = new FormData(); form.append('file', selected)
      xhr.open('POST', '/v1/spaces/' + encodeURIComponent(id) + '/assets')
      xhr.setRequestHeader('X-User-ID', this.userId); xhr.timeout = 900000
      const abort = () => xhr.abort()
      signal.addEventListener('abort', abort, { once: true })
      xhr.onloadend = () => signal.removeEventListener('abort', abort)
      xhr.upload.onprogress = event => progress({ loaded: event.loaded, total: event.total || selected.size })
      xhr.onerror = () => reject(Error('space_media_upload_failed'))
      xhr.ontimeout = () => reject(Error('space_media_upload_failed'))
      xhr.onabort = () => reject(new DOMException('Cancelled', 'AbortError'))
      xhr.onload = () => {
        try { const value = JSON.parse(xhr.responseText); if (xhr.status < 200 || xhr.status >= 300) reject(Error(value.error)); else resolve(value) } catch { reject(Error('space_media_upload_failed')) }
      }
      if (signal.aborted) reject(new DOMException('Cancelled', 'AbortError')); else xhr.send(form)
    })
    while (!signal.aborted) {
      try { return { assetId: (await upload()).id } }
      catch (error) {
        if (signal.aborted || (error as Error)?.name === 'AbortError') return null
        const message = this.translate?.(mediaError(error)) ?? mediaError(error)
        if (!window.confirm(message + '\n' + (this.translate?.('Upload failed. Retry?') ?? 'Upload failed. Retry?'))) throw error
      }
    }
    return null
  }
  async open(id: string, key: string) {
    const asset = await this.get(id, key)
    if (!asset.mime.startsWith('image/') && !asset.mime.startsWith('video/')) return this.download(id, key)
    const dialog = document.createElement('dialog')
    dialog.style.cssText = 'padding:16px;border:0;border-radius:16px;max-width:95vw;max-height:95vh;background:#fff;'
    const media = document.createElement(asset.mime.startsWith('image/') ? 'img' : 'video')
    media.src = this.url(id, key, asset.mime.startsWith('video/') ? 'playback' : 'original')
    media.style.cssText = 'display:block;max-width:88vw;max-height:80vh;object-fit:contain;'
    if (media instanceof HTMLVideoElement) { media.controls = true; media.playsInline = true }
    const close = document.createElement('button'); close.textContent = '×'; close.setAttribute('aria-label', this.translate?.('Close') ?? 'Close')
    close.style.cssText = 'display:block;margin-left:auto;min-width:44px;min-height:44px;font-size:24px'
    const finish = () => { if (media instanceof HTMLVideoElement) media.pause(); dialog.remove() }
    close.onclick = finish; dialog.onclose = finish; dialog.append(close, media); document.body.append(dialog); dialog.showModal()
  }
  private save(url: string, name: string) {
    const a = document.createElement('a'); a.href = url; a.download = name; document.body.append(a); a.click(); a.remove()
  }
  async download(id: string, key: string) { const asset = await this.get(id, key); this.save(this.url(id, key) + '&download=1', asset.name) }
}
