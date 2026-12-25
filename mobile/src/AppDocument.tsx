import { useEffect, useMemo, useRef, useState } from 'react'
import { AppState, Text, View } from 'react-native'
import { WebView } from 'react-native-webview'
import { handleAppMessage, type AppRequest } from '../../frontend/src/apps/bridge'
import { mediaDocument, mediaLabelKeys } from '../../frontend/src/apps/documentMedia'
import { bareCanvas, type AppLook } from '../../frontend/src/apps/environment'
import { AppShell } from '../../frontend/src/apps/shell'
import { useAppCache } from '../../frontend/src/apps/cacheContext'
import type { MediaProgress } from '../../frontend/src/apps/media'
import { Button, s } from './ui'
import { useLocale } from './locale'
import { usePhoneEnvironment } from './apps/environment'
import { NativeDocument } from './apps/NativeDocument'
import { useAppRecords } from './apps/useAppRecords'

export function AppDocument({ folder, paused = false, title = '', shell, ...props }: { id: string; title?: string; look?: AppLook; shell?: AppShell; build?: string; html: string; request: AppRequest; readOnly?: boolean; folder?: string; paused?: boolean }) {
  const own = useMemo(() => new AppShell(), [])
  return folder && !props.readOnly ? <NativeDocument {...props} build={props.build ?? ''} title={title} shell={shell ?? own} folder={folder} paused={paused} /> : <PreviewDocument {...props} />
}

function PreviewDocument({ id, build = '', html, request, readOnly = false, look }: { id: string; look?: AppLook; build?: string; html: string; request: AppRequest; readOnly?: boolean }) {
  const web = useRef<WebView<{}>>(null), inflight = useRef(0), transfers = useRef(new Set<AbortController>())
  const cache = useAppCache(), media = cache.media, { t } = useLocale()
  const [upload, setUpload] = useState<MediaProgress>()
  const labels = JSON.stringify(Object.fromEntries(mediaLabelKeys.map(key => [key, t(key)])))
  const environment = usePhoneEnvironment(look)
  const source = useMemo(() => {
    return { html: mediaDocument(html, media ? { baseURL: media.baseURL(id), query: media.query, build, preview: readOnly, labels: JSON.parse(labels) } : undefined, environment) }
  }, [html, readOnly, media, id, build, labels, environment])
  const tell = (message: unknown) => web.current?.injectJavaScript('window.kamiReceive(' + JSON.stringify(message).replace(/</g, '\\u003c') + ');true;')
  const recordStatus = useAppRecords(id, () => tell({ channel: 'kami-app-records-changed' }), readOnly)
  useEffect(() => cache.watchState(id, value => tell({ channel: 'kami-app-changed', value })), [cache, id])
  useEffect(() => {
    const listener = AppState.addEventListener('change', value => {
      if (value !== 'active') web.current?.injectJavaScript("document.querySelectorAll('video,audio').forEach(v=>v.pause());true;")
    })
    return () => { listener.remove(); transfers.current.forEach(controller => controller.abort()); transfers.current.clear() }
  }, [source])
  return <>
    <WebView<{}> ref={web} source={source} originWhitelist={['*']}
      onMessage={event => {
        if (inflight.current >= 8 || event.nativeEvent.data.length > 3 * 1024 * 1024) return
        let message: unknown
        try { message = JSON.parse(event.nativeEvent.data) } catch { return }
        inflight.current++
        const controller = new AbortController(); transfers.current.add(controller)
        const picking = (message as { method?: string })?.method === 'assets.pick'
        if (picking && !readOnly) setUpload({ loaded: 0, total: 0 })
        const timeout = picking ? setTimeout(() => controller.abort(), 900000) : undefined
        const records = typeof (message as { method?: unknown })?.method === 'string' && (message as { method: string }).method.startsWith('records.')
        void handleAppMessage(message, id, records ? cache.pageRequest(id, readOnly) : request, readOnly, media ? { transport: media, signal: controller.signal, progress: setUpload } : undefined).then(reply => {
          if (reply) tell(reply)
        }).finally(() => { clearTimeout(timeout); inflight.current--; transfers.current.delete(controller); if (picking) setUpload(undefined) })
      }}
      onShouldStartLoadWithRequest={r => r.url === 'about:blank' || r.url === 'about:srcdoc'}
      javaScriptCanOpenWindowsAutomatically={false} setSupportMultipleWindows={false}
      allowFileAccess={false} allowFileAccessFromFileURLs={false} allowUniversalAccessFromFileURLs={false}
      sharedCookiesEnabled={false} thirdPartyCookiesEnabled={false} domStorageEnabled={false}
      allowsInlineMediaPlayback allowsFullscreenVideo mediaPlaybackRequiresUserAction
      accessible={!readOnly} importantForAccessibility={readOnly ? 'no-hide-descendants' : 'auto'} accessibilityElementsHidden={readOnly}
      scrollEnabled={!readOnly} bounces={!readOnly} showsVerticalScrollIndicator={!readOnly}
      style={{ flex: 1, backgroundColor: bareCanvas }} />
    {recordStatus}
    {upload && !readOnly && <View style={[s.panel, { position: 'absolute', bottom: 16, left: 16, right: 16 }]}>
      <Text>{t('Uploading…')}{upload.total ? ' ' + Math.min(100, Math.round(upload.loaded * 100 / upload.total)) + '%' : ''}</Text>
      <Button label={t('取消')} onPress={() => transfers.current.forEach(controller => controller.abort())} />
    </View>}
  </>
}
