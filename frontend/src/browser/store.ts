export type BrowserTab = { tabId: string; title: string; url: string; active: boolean; label?: string }
export type BrowserOperation = { id: string; action: string; startedAt?: number; endedAt?: number; timestamp: number }
export type BrowserSession = {
  key: string; agentSessionId: string; browserSession: string; instanceId: string; connected: boolean
  frame?: string; width: number; height: number; tabs: BrowserTab[]; url: string; latestOperation?: BrowserOperation
}
export type BrowserActivity = { key: string; id: string; type: 'command' | 'result' }
export type BrowserRequest = { instanceId: string; channel: string; message: unknown }

// Page activity is driven by structured browser operations, never Shell text.
const browsing = new Set([
  'launch', 'navigate', 'back', 'forward', 'reload', 'pushstate',
  'click', 'dblclick', 'hover', 'focus', 'fill', 'type', 'press', 'keydown', 'keyup',
  'keyboard', 'keyboard_type', 'keyboard_inserttext', 'mouse', 'mousedown', 'mouseup', 'mousemove',
  'clear', 'selectall', 'setvalue', 'dispatch', 'highlight', 'bringtofront', 'inserttext', 'wheel', 'swipe', 'input_mouse', 'input_keyboard', 'input_touch',
  'scroll', 'scrollintoview', 'drag', 'tap', 'check', 'uncheck', 'select', 'upload',
  'boundingbox', 'innertext', 'innerhtml', 'inputvalue', 'count', 'styles',
  'waitforurl', 'waitforloadstate', 'waitforfunction', 'waitfordownload', 'mainframe',
  'getbyrole', 'getbytext', 'getbylabel', 'getbyplaceholder', 'getbyalttext', 'getbytitle', 'getbytestid', 'nth', 'evalhandle', 'multiselect',
  'snapshot', 'screenshot', 'title', 'url', 'content', 'evaluate', 'get', 'get_text', 'get_html',
  'wait', 'wait_for', 'find', 'pdf', 'download', 'frame', 'tab_new', 'tab_switch', 'tab_list', 'tab_close', 'window_new',
])
export function isBrowserActivity(event: Record<string, unknown>) {
  return (event.type === 'command' || event.type === 'result') && typeof event.id === 'string' &&
    typeof event.action === 'string' && browsing.has(event.action)
}
const object = (value: unknown): Record<string, unknown> | undefined => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : undefined

/** Existing SSE transport fans out observations; it holds no browser records. */
export class BrowserEvents {
  private listeners = new Set<(input: unknown) => void>()
  readonly request: (input: BrowserRequest) => Promise<unknown>
  constructor(request: (input: BrowserRequest) => Promise<unknown>) { this.request = request }
  receive = (input: unknown) => this.listeners.forEach(listener => listener(input))
  subscribe = (listener: (input: unknown) => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
}

/** Ephemeral data belonging to one mounted Agent chat, independent of its journal. */
export class SessionBrowserState {
  private sessions = new Map<string, BrowserSession>()
  private listeners = new Set<() => void>()
  private operations = new Set<(event: BrowserActivity) => void>()
  readonly agentSessionId: string
  private request: (input: BrowserRequest) => Promise<unknown>
  constructor(agentSessionId: string, request: (input: BrowserRequest) => Promise<unknown>) { this.agentSessionId = agentSessionId; this.request = request }
  get = (key: string) => this.sessions.get(key)
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  onOperation = (listener: (event: BrowserActivity) => void) => { this.operations.add(listener); return () => { this.operations.delete(listener) } }
  private changed() { this.listeners.forEach(listener => listener()) }
  selectTab = async (key: string, tabId: string) => {
    const session = this.get(key)
    if (!session) return
    await this.request({ instanceId: session.instanceId, channel: 'browser', message: { action: 'select-tab', agentSessionId: this.agentSessionId, browserSession: session.browserSession, tabId } })
  }
  receive(input: unknown) {
    const stream = object(input)
    if (!stream || stream.channel !== 'browser' || !['agent-browser', '@kami/plugin-agent-browser'].includes(String(stream.plugin)) || typeof stream.instanceId !== 'string') return
    const message = object(stream.message)
    if (!message) return
    const instanceId = stream.instanceId
    if (message.type === 'stream.closed') {
      for (const [key, session] of this.sessions) if (session.instanceId === instanceId) this.sessions.delete(key)
      this.changed(); return
    }
    if (message.agentSessionId !== this.agentSessionId || typeof message.browserSession !== 'string' || !/^[a-zA-Z0-9_-]{1,128}$/.test(message.browserSession)) return
    const key = `${instanceId}/${message.browserSession}`
    const empty = (): BrowserSession => ({ key, agentSessionId: this.agentSessionId, browserSession: message.browserSession as string, instanceId, connected: false, width: 1280, height: 720, tabs: [], url: '' })
    if (message.type === 'session.added') {
      if (!this.sessions.has(key)) { this.sessions.set(key, empty()); this.changed() }
      return
    }
    if (message.type === 'session.removed') { this.sessions.delete(key); this.changed(); return }
    const event = object(message.event)
    if (message.type !== 'session.event' || !event) return
    const activity = isBrowserActivity(event)
    const previous = this.sessions.get(key)
    // First real operation is sufficient; metadata and frame ordering is irrelevant.
    if (!previous && !activity) return
    const next = { ...(previous ?? empty()), connected: true }
    if (event.type === 'frame' && typeof event.data === 'string' && /^[A-Za-z0-9+/=\r\n]+$/.test(event.data)) {
      next.frame = `data:${event.data.startsWith('iVBOR') ? 'image/png' : 'image/jpeg'};base64,${event.data}`
      const metadata = object(event.metadata)
      if (typeof metadata?.deviceWidth === 'number' && metadata.deviceWidth > 0) next.width = metadata.deviceWidth
      if (typeof metadata?.deviceHeight === 'number' && metadata.deviceHeight > 0) next.height = metadata.deviceHeight
    } else if (event.type === 'frame_clear') next.frame = undefined
    else if (event.type === 'status' || event.type === 'connection') next.connected = event.connected === true
    else if (event.type === 'url' && typeof event.url === 'string') { if (next.url && next.url !== event.url) next.frame = undefined; next.url = event.url }
    else if (event.type === 'tabs' && Array.isArray(event.tabs)) {
      const previousTab = next.tabs.find(tab => tab.active)
      next.tabs = event.tabs.filter(item => object(item) && typeof item.tabId === 'string' && typeof item.url === 'string').map(item => ({ tabId: item.tabId, title: typeof item.title === 'string' ? item.title : '', url: item.url, active: item.active === true, label: typeof item.label === 'string' ? item.label : undefined }))
      const activeTab = next.tabs.find(tab => tab.active)
      if (previousTab && (previousTab.tabId !== activeTab?.tabId || previousTab.url !== activeTab?.url)) next.frame = undefined
      next.url = activeTab?.url ?? ''
    } else if (activity) {
      const prior = next.latestOperation, id = event.id as string
      // An older result cannot overwrite a newer command. No operation history is kept.
      if (event.type === 'result' && prior && prior.id !== id) return
      const timestamp = typeof event.timestamp === 'number' ? event.timestamp : Date.now()
      if (prior && prior.id !== id && timestamp < prior.timestamp) return
      next.latestOperation = { ...(prior?.id === id ? prior : {}), id, action: event.action as string, timestamp,
        ...(event.type === 'command' ? { startedAt: timestamp } : { endedAt: timestamp }) }
    } else return
    this.sessions.set(key, next); this.changed()
    if (activity) this.operations.forEach(listener => listener({ key, id: event.id as string, type: event.type as 'command' | 'result' }))
  }
}

export function browserTitle(session: BrowserSession, fallback: string) {
  const active = session.tabs.find(tab => tab.active)
  if (active?.title) return active.title
  try { return new URL(session.url).hostname || fallback } catch { return fallback }
}
export function operationLabel(operation?: BrowserOperation) {
  if (!operation) return 'Waiting for page…'
  return operation.endedAt === undefined ? 'Running' : 'Finished'
}
