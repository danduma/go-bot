import { useEffect, useMemo, useRef, useState } from 'react'
import { AppState, View } from 'react-native'
import { AppView, type AppViewHandle, type AppStart } from '../../modules/app-view'
import { appPath, handleAppMessage, type AppRequest } from '../../../frontend/src/apps/bridge'
import { bareCanvas, type AppLook } from '../../../frontend/src/apps/environment'
import type { AppShell } from '../../../frontend/src/apps/shell'
import { useAppCache } from '../../../frontend/src/apps/cacheContext'
import { Button, Hint } from '../ui'
import { useLocale } from '../locale'
import { usePhoneEnvironment } from './environment'
import { ShellView } from './ShellView'
import { nativeStartScript } from './nativeBridge'
import { appBuildText } from './strings'
import { useAppRecords } from './useAppRecords'

export function NativeDocument({ id, title, build, folder, html, request, paused, look, shell }: { id: string; title: string; build: string; folder: string; html: string; request: AppRequest; paused: boolean; look?: AppLook; shell: AppShell }) {
  const view = useRef<AppViewHandle>(null), current = useRef<AppStart>({ appId: id, start: 0 })
  const replies = useRef<{ page: AppStart; text: string }[]>([])
  const [background, setBackground] = useState(AppState.currentState !== 'active')
  const lost = useRef(false)
  const [stopped, setStopped] = useState('')
  const { t, language } = useLocale(), cache = useAppCache()
  const environment = usePhoneEnvironment(look)
  const startScript = useMemo(() => nativeStartScript(html, environment), [html, environment])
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
  useEffect(() => { void tell({ ...current.current }, JSON.stringify({ channel: 'kami-app-environment', value: environment })) }, [environment])
  useEffect(() => {
    shell.send = message => { void tell({ ...current.current }, JSON.stringify(message)) }
    shell.goBack = async () => await view.current?.goBack() ?? false
    shell.report = problem => { void cache.request(appPath(id) + '/errors', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ build, ...problem }) }).catch(() => {}) }
    return () => { shell.send = shell.goBack = shell.report = undefined; shell.reset() }
  }, [shell, cache, id, build])
  // iOS may end the page of an app that is out of sight. It starts again when it is needed.
  useEffect(() => { if (!asleep && stopped === 'crashed' && lost.current) restart() }, [asleep, stopped])
  function restart() { lost.current = false; setStopped(''); shell.reset(); void view.current?.reload() }
  useEffect(() => () => { current.current = { appId: '', start: 0 }; replies.current = [] }, [])
  return <View style={{ flex: 1, backgroundColor: bareCanvas }}>
    <AppView ref={view} appId={id} folder={folder} allowed={[]} lockdown={false} paused={asleep} startScript={startScript}
      style={{ flex: 1 }}
      onReady={({ nativeEvent }) => {
        if (nativeEvent.appId !== id) return
        current.current = nativeEvent; replies.current = []; setStopped(''); shell.reset()
      }}
      onMessage={({ nativeEvent }) => {
        if (!matches(nativeEvent)) return
        let message: unknown
        try { message = JSON.parse(nativeEvent.data) } catch { return }
        const page = { appId: nativeEvent.appId, start: nativeEvent.start }
        const records = typeof (message as { method?: unknown })?.method === 'string' && (message as { method: string }).method.startsWith('records.')
        void handleAppMessage(message, id, records ? cache.pageRequest(id) : request, false, undefined, shell).then(reply => {
          if (reply) void tell(page, JSON.stringify(reply))
        })
      }}
      onStopped={({ nativeEvent }) => { if (nativeEvent.appId === id) { lost.current = asleep; setStopped(nativeEvent.reason) } }}
      onRefused={({ nativeEvent }) => {
        // Only an https address is offered to the owner. Other refusals need no answer.
        if (nativeEvent.what === 'navigation' && matches(nativeEvent)) try { void Promise.resolve(shell.open(nativeEvent.url)) } catch { /* Not a page Kami opens. */ }
      }} />
    {!stopped && <ShellView shell={shell} title={title} restart={restart} />}
    {recordStatus}
    {!!stopped && <View style={{ padding: 16 }}>
      <Hint error>{stopped === 'closedKami' ? appBuildText(language, 'closed') : t('Could not open app.')}</Hint>
      <Button label={t('Retry')} onPress={restart} />
    </View>}
  </View>
}
