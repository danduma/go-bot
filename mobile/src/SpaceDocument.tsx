import { useEffect, useMemo, useRef, useState } from 'react'
import { AppState, Text, View } from 'react-native'
import { WebView } from 'react-native-webview'
import { handleSpaceMessage, type SpaceRequest } from '../../frontend/src/spaces/bridge'
import { mediaDocument, mediaLabelKeys } from '../../frontend/src/spaces/documentMedia'
import { useSpaceCache } from '../../frontend/src/spaces/cacheContext'
import type { MediaProgress } from '../../frontend/src/spaces/media'
import { Button, s } from './ui'
import { useLocale } from './locale'

export function SpaceDocument({ id, html, request, readOnly = false }: { id: string; html: string; request: SpaceRequest; readOnly?: boolean }) {
  const web = useRef<WebView<{}>>(null), inflight = useRef(0), transfers = useRef(new Set<AbortController>())
  const media = useSpaceCache().media, { t } = useLocale()
  const [upload, setUpload] = useState<MediaProgress>()
  const labels = JSON.stringify(Object.fromEntries(mediaLabelKeys.map(key => [key, t(key)])))
  const source = useMemo(() => {
    return { html: mediaDocument(html, media ? { baseURL: media.baseURL(id), query: media.query, preview: readOnly, labels: JSON.parse(labels) } : undefined) }
  }, [html, readOnly, media, id, labels])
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
        void handleSpaceMessage(message, id, request, readOnly, media ? { transport: media, signal: controller.signal, progress: setUpload } : undefined).then(reply => {
          if (reply) web.current?.injectJavaScript('window.goBotSpaceReceive(' + JSON.stringify(reply).replace(/</g, '\\u003c') + ');true;')
        }).finally(() => { clearTimeout(timeout); inflight.current--; transfers.current.delete(controller); if (picking) setUpload(undefined) })
      }}
      onShouldStartLoadWithRequest={r => r.url === 'about:blank' || r.url === 'about:srcdoc'}
      javaScriptCanOpenWindowsAutomatically={false} setSupportMultipleWindows={false}
      allowFileAccess={false} allowFileAccessFromFileURLs={false} allowUniversalAccessFromFileURLs={false}
      sharedCookiesEnabled={false} thirdPartyCookiesEnabled={false} domStorageEnabled={false}
      allowsInlineMediaPlayback allowsFullscreenVideo mediaPlaybackRequiresUserAction
      accessible={!readOnly} importantForAccessibility={readOnly ? 'no-hide-descendants' : 'auto'} accessibilityElementsHidden={readOnly}
      scrollEnabled={!readOnly} bounces={!readOnly} showsVerticalScrollIndicator={!readOnly}
      style={{ flex: 1, backgroundColor: '#fff' }} />
    {upload && !readOnly && <View style={[s.panel, { position: 'absolute', bottom: 16, left: 16, right: 16 }]}>
      <Text>{t('Uploading…')}{upload.total ? ' ' + Math.min(100, Math.round(upload.loaded * 100 / upload.total)) + '%' : ''}</Text>
      <Button label={t('取消')} onPress={() => transfers.current.forEach(controller => controller.abort())} />
    </View>}
  </>
}
