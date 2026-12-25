import { useEffect, useMemo, useRef, useState } from 'react'
import { AppState, View } from 'react-native'
import { AppView, type AppViewHandle, type AppStart } from '../../modules/app-view'
import { handleAppMessage, type AppRequest } from '../../../frontend/src/apps/bridge'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { Button, Hint } from '../ui'
import { useLocale } from '../locale'
import { nativeStartScript } from './nativeBridge'
import { appBuildText } from './strings'
import { useAppRecords } from './useAppRecords'

export function NativeDocument({ id, folder, html, request, paused }: { id: string; folder: string; html: string; request: AppRequest; paused: boolean }) {
  const view = useRef<AppViewHandle>(null), current = useRef<AppStart>({ appId: id, start: 0 })
  const replies = useRef<{ page: AppStart; text: string }[]>([])
  const [background, setBackground] = useState(AppState.currentState !== 'active')
  const [stopped, setStopped] = useState('')
  const { t, language } = useLocale(), cache = useAppCache()
  const startScript = useMemo(() => nativeStartScript(html), [html])
  const asleep = paused || background
  const matches = (page: AppStart) => page.appId === id && current.current.appId === page.appId && current.current.start === page.start
  const tell = async (page: AppStart, text: string) => {
    if (!matches(page)) return
    const sent = await view.current?.postMessage(page.appId, page.start, text)
    if (!sent && matches(page)) replies.current.push({ page, text })
  }
  const recordStatus = useAppRecords(id, () => {
    void tell({ ...current.current }, JSON.stringify({ channel: 'kami-app-records-changed' }))
  })
  useEffect(() => {
    const listener = AppState.addEventListener('change', state => setBackground(state !== 'active'))
    return () => listener.remove()
  }, [])
  useEffect(() => {
    if (asleep) return
    const waiting = replies.current.splice(0)
    waiting.forEach(reply => { void tell(reply.page, reply.text) })
  }, [asleep])
  useEffect(() => cache.watchState(id, value => {
    void tell({ ...current.current }, JSON.stringify({ channel: 'kami-app-changed', value }))
  }), [cache, id])
  useEffect(() => () => { current.current = { appId: '', start: 0 }; replies.current = [] }, [])
  return <View style={{ flex: 1 }}>
    <AppView ref={view} appId={id} folder={folder} allowed={[]} lockdown={false} paused={asleep} startScript={startScript}
      style={{ flex: 1 }}
      onReady={({ nativeEvent }) => {
        if (nativeEvent.appId !== id) return
        current.current = nativeEvent; replies.current = []; setStopped('')
      }}
      onMessage={({ nativeEvent }) => {
        if (!matches(nativeEvent)) return
        let message: unknown
        try { message = JSON.parse(nativeEvent.data) } catch { return }
        const page = { appId: nativeEvent.appId, start: nativeEvent.start }
        const records = typeof (message as { method?: unknown })?.method === 'string' && (message as { method: string }).method.startsWith('records.')
        void handleAppMessage(message, id, records ? cache.pageRequest(id) : request).then(reply => {
          if (reply) void tell(page, JSON.stringify(reply))
        })
      }}
      onStopped={({ nativeEvent }) => { if (nativeEvent.appId === id) setStopped(nativeEvent.reason) }} />
    {recordStatus}
    {!!stopped && <View style={{ padding: 16 }}>
      <Hint error>{stopped === 'closedKami' ? appBuildText(language, 'closed') : t('Could not open app.')}</Hint>
      <Button label={t('Retry')} onPress={() => { setStopped(''); void view.current?.reload() }} />
    </View>}
  </View>
}
