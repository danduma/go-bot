import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { frameDocument, handleAppMessage, type AppRequest } from './bridge'
import { useAppCache } from './cacheContext'
import { mediaLabelKeys } from './documentMedia'
import type { MediaProgress } from './media'

// Full pages and chat previews use the same runtime and resource mapping.
export function AppDocument({ id, title, build = '', html, request, readOnly = false }: {
  id: string; title: string; build?: string; html: string; request: AppRequest; readOnly?: boolean
}) {
  const cache = useAppCache(), media = cache.media
  const frame = useRef<HTMLIFrameElement>(null), pending = useRef(0), transfers = useRef(new Set<AbortController>())
  const [upload, setUpload] = useState<MediaProgress>()
  const labels = JSON.stringify(Object.fromEntries(mediaLabelKeys.map(key => [key, media?.translate?.(key) ?? key])))
  const doc = useMemo(() => frameDocument(html, media ? { baseURL: media.baseURL(id), query: media.query, build, preview: readOnly, labels: JSON.parse(labels) } : undefined), [html, media, id, build, readOnly, labels])
  useEffect(() => () => { doc.dispose(); transfers.current.forEach(controller => controller.abort()); transfers.current.clear() }, [doc])
  const receive = useCallback((event: MessageEvent) => {
    if (event.source !== frame.current?.contentWindow || event.origin !== 'null' || pending.current >= 8) return
    pending.current++
    const target = event.source as Window, controller = new AbortController()
    transfers.current.add(controller)
    const picking = event.data?.method === 'assets.pick'
    if (picking && !readOnly) setUpload({ loaded: 0, total: 0 })
    const timeout = picking ? setTimeout(() => controller.abort(), 900000) : undefined
    void handleAppMessage(event.data, id, request, readOnly, media ? { transport: media, signal: controller.signal, progress: setUpload } : undefined).then(reply => {
      if (reply && frame.current?.contentWindow === target) target.postMessage(reply, '*')
    }).finally(() => { clearTimeout(timeout); pending.current--; transfers.current.delete(controller); if (picking) setUpload(undefined) })
  }, [id, request, readOnly, media])
  useEffect(() => {
    window.addEventListener('message', receive)
    const pause = () => frame.current?.contentWindow?.postMessage({ channel: 'kami-app-pause' }, '*')
    window.addEventListener('blur', pause)
    return () => { window.removeEventListener('message', receive); window.removeEventListener('blur', pause) }
  }, [receive])
  useEffect(() => cache.watchState(id, value => frame.current?.contentWindow?.postMessage({ channel: 'kami-app-changed', value }, '*')), [cache, id])
  return <>
    <iframe ref={frame} title={title} className="app-frame" tabIndex={readOnly ? -1 : undefined} sandbox="allow-scripts allow-forms allow-downloads" allowFullScreen referrerPolicy="no-referrer" srcDoc={doc.document} />
    {upload && !readOnly && <div className="app-upload-progress" role="status"><progress value={upload.loaded} max={upload.total || 1} /><button type="button" onClick={() => transfers.current.forEach(controller => controller.abort())}>{media?.translate?.('Cancel') ?? 'Cancel'}</button></div>}
  </>
}
