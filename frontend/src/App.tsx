import { platform } from './platform'
import { parseRoute, routePath, type AppRoute, type SettingsTab } from './navigation/routes'
import { boardTitles } from './board/board'
import { boardClient } from './board/client'
import type { BoardPage } from './board/board'
import { BrowserEvents } from './browser/store'
import { BrowserAppMedia } from './apps/browserMedia'
import { DesignKami } from './bots/LookPicker'
import { useChief, useChiefAccount } from './bots/chief'
import { onPageShown } from './bots/ChiefContext'
import { Introduction } from './onboarding/Introduction'
import { goals } from './onboarding/steps'
import { placeText } from './apps/placeText'
import { AppCache } from './apps/cache'
import type { AppRow } from './apps/bridge'
import { browserAppStorage } from './apps/browserStorage'
import { AppCacheContext } from './apps/cacheContext'
import { PlacesContext } from './apps/placesContext'
import { TopicsManager } from './topics/TopicsManager'
import { TopicsContext } from './topics/useTopics'
import type { Topic } from './tasks/duties'
import { useCallback, useMemo, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useLocale } from './locale'
import { Bot, ArrowLeft, FolderOpen, Globe, Image, Languages, MessagesSquare, Plug, SlidersHorizontal, Smartphone, Sparkles, SquareTerminal, UserRoundPen, X } from 'lucide-react'
import { request, APIError, archiveSession, renameSession, createSession, openAccount, readWaiting, accountStartError, readHostStream, stopHost, onSignedOut, signOut, type SessionRow } from './api/controller'
import { AccountEntry } from './AccountEntry'
import { saveAccount, savedAccount, type SavedAccount } from './savedAccount'
import { Chat, type Outgoing, type Reveal } from './chat/Chat'
import { drafts } from './chat/Composer'
import { TranscriptCache } from './chat/transcriptCache'
import { HostConnection } from './chat/hostConnection'
import { Sidebar } from './sessions/Sidebar'
import { HostFiles } from './files/HostFiles'
import { ExtensionDialogs } from './extensions/Dialogs'
import { ModelRequiredDialog } from './chat/ModelRequiredDialog'
import { preparePlugins } from './api/extensions'
import { imageGenerationSettingsEnabled } from './features'
import { AgentsManager } from './agents/AgentsManager'
import { AgentsContext } from './agents/useAgents'
import { WaitingMenu, WorkingMenu } from './agents/HeaderMenus'
import { WaitingList, type WaitingItem } from './agents/waiting'
import { agentsAPI } from './api/agents'
import { memoryApi } from './memory/memory'
import { MemoryManager } from './memory/MemoryManager'
import { fetchPagesWhenIdle, Page, separate } from './layout/Page'
import { NavigationRail } from './layout/NavigationRail'
import { ThemeToggle } from './layout/Theme'
import { WorkspaceHeader } from './layout/WorkspaceHeader'

const BoardView = separate(() => import('./board/Pages').then(module => module.BoardView))
const Personality = separate(() => import('./board/Personality').then(module => module.Personality))
const Apps = separate(() => import('./apps/Apps').then(module => module.Apps))
const Language = separate(() => import('./settings/Language').then(module => module.Language))
const Speech = separate(() => import('./settings/Speech').then(module => module.Speech))
const Proactive = separate(() => import('./settings/Proactive').then(module => module.Proactive))
const Models = separate(() => import('./settings/Models').then(module => module.Models))
const ToolProviders = separate(() => import('./settings/ToolProviders').then(module => module.ToolProviders))
const Connections = separate(() => import('./settings/Connections').then(module => module.Connections))
const Agents = separate(() => import('./settings/Agents').then(module => module.Agents))
const Channels = separate(() => import('./settings/Channels').then(module => module.Channels))
const PhonePairing = separate(() => import('./settings/PhonePairing').then(module => module.PhonePairing))
const Plugins = separate(() => import('./extensions/Plugins').then(module => module.Plugins))
const MemoryPage = separate(() => import('./memory/MemoryPage').then(module => module.MemoryPage))
const Tasks = separate(() => import('./tasks/Tasks').then(module => module.Tasks))

function currentRoute(): AppRoute {
  return parseRoute(address(), imageGenerationSettingsEnabled)
}
/** The page with its filter, to come back to. */
function address() { return window.location.pathname + window.location.search }

function settingsNavigationAllowed(resume: () => void) {
  return window.dispatchEvent(new CustomEvent('kami:settings-navigation', { cancelable: true, detail: { resume } }))
}

function currentSession() {
  const route = currentRoute()
  return route.section === 'chats' ? route.id : undefined
}

function errorDeleting(error: unknown) {
  if (error instanceof APIError && error.message === 'session_busy') return 'This chat is busy. Try again when it finishes.'
  if (error instanceof APIError && error.message === 'session_has_schedule') return 'This chat still has scheduled reminders. Remove them before deleting it.'
  return 'The chat could not be deleted. Try again.'
}

export function App() {
  useEffect(fetchPagesWhenIdle, [])
  const [account, setAccount] = useState(savedAccount)
  const [lastName, setLastName] = useState<string>()
  const change = useCallback((next?: SavedAccount) => { saveAccount(next); setAccount(next) }, [])
  const userId = account?.userId
  useEffect(() => onSignedOut(() => { setLastName(userId); change() }), [userId, change])
  const leave = () => window.history.replaceState(null, '', '/')
  return <ExtensionDialogs>{account && !account.paused ? <AccountChat key={account.userId} userId={account.userId} appAccess={account.appAccess}
    onStopped={() => { leave(); change({ ...account, paused: true }) }}
    onSignOut={() => { leave(); drafts.forget(account.userId + '/'); void signOut().catch(() => {}); setLastName(undefined); change() }} />
    : <AccountEntry key={lastName} saved={account} lastName={lastName} onOpen={(next, created) => {
      if (created) leave()
      change({ userId: next.userId, appAccess: next.appAccess })
    }} />}</ExtensionDialogs>
}

function AccountChat({ userId, appAccess, onStopped, onSignOut }: { userId: string; appAccess: string; onStopped: () => void; onSignOut: () => void }) {
  const { t, language } = useLocale()
 const appRequest = useCallback(<T,>(path: string, options?: RequestInit) => request<T>(path, options, userId), [userId])
  const [appCache] = useState(() => new AppCache(appRequest, browserAppStorage(platform.origin() + '/' + userId), new BrowserAppMedia(platform.origin() + '/' + userId, userId, appAccess, appRequest)))
  const [topics] = useState(() => new TopicsManager(appRequest))
  const [memory] = useState(() => new MemoryManager(memoryApi(appRequest)))
  const anyUnread = useSyncExternalStore(topics.subscribe, topics.anyUnread)
  const board = useMemo(() => boardClient(userId), [userId])
  if (appCache.media) appCache.media.translate = t
  const [browserEvents] = useState(() => new BrowserEvents(input => request('/v1/host/plugins/streams/request', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) }, userId)))
  const [transcriptCache] = useState(() => {
    const cache = new TranscriptCache((id, sid, seq, replay, time) => { void appCache.shown(id, sid, seq, replay, time).catch(() => {}) })
    cache.onAttention = platform.onAttention
    return cache
  })
  const [agents] = useState(() => new AgentsManager(agentsAPI(userId), () => !document.hidden))
  const [waiting] = useState(() => new WaitingList(() => readWaiting(userId)))
  const [reveal, setReveal] = useState<Reveal>()
  const revealTaken = useCallback(() => setReveal(undefined), [])
  const [agentAccount, setAgentAccount] = useState<{ id: string }>()
  const [, updateSummaries] = useState(0)
  const [route, setRoute] = useState(currentRoute)
  const section = route.section
  const settingsTab = route.section === 'settings' ? route.tab : undefined
  const mailOnly = route.section === 'settings' && Boolean(route.mail)
  const appId = route.section === 'apps' ? route.id : undefined

  // The chat of an app stands over the running app until another page is shown.
  const [appTalk, setAppTalk] = useState<{ app: string; chat: string }>()
  const talking = appId && appTalk?.app === appId ? appTalk.chat : undefined
  const boardPage = route.section === 'board' ? route.page : undefined
  const [meeting, setMeeting] = useState<'first' | 'again'>()
  const chief = useChief()
  const [newcomer, setNewcomer] = useState<{ starters: boolean }>()
  const greet = useCallback((starters: boolean) => setNewcomer({ starters }), [])
  // The account knows whether its user has met Kami, perhaps on another device.
  useEffect(() => {
    if (!newcomer || chief.account === 'away' || chief.account === 'loading') return
    setNewcomer(undefined)
    if (!chief.introduced) setMeeting(newcomer.starters ? 'first' : 'again')
  }, [newcomer, chief.account, chief.introduced])
  const [outgoing, setOutgoing] = useState<Outgoing>()
  const [selectedPlugin, setSelectedPlugin] = useState<string>()
  const workspaceOpen = section !== 'chats'
  const [settingsVersion, setSettingsVersion] = useState(0)
  const [hostReady, setHostReady] = useState(false)
  useChiefAccount(userId, board.calls, hostReady, onPageShown)
  const openingApp = useRef(appId)
  useEffect(() => {
    if (hostReady && openingApp.current) {
      void appCache.visit(openingApp.current).catch(() => {})
      openingApp.current = undefined
    }
  }, [hostReady, appCache])

  const [mainSessionId, setMainSessionId] = useState('')
  const [preparingPlugins, setPreparingPlugins] = useState(false)
  const [prepareError, setPrepareError] = useState(false)
  const [modelRequired, setModelRequired] = useState(false)
  const initialLocale = useRef(language)
  async function prepare() {
    setPreparingPlugins(true); setPrepareError(false)
    try { await preparePlugins(userId) }
    catch { setPrepareError(true) }
    finally { setPreparingPlugins(false) }
  }
  const [stoppingHost, setStoppingHost] = useState(false)
  const [stopHostError, setStopHostError] = useState('')
  const [hostAttempt, setHostAttempt] = useState(0)
  const [needsModel, setNeedsModel] = useState(false)
  const [selected, setSelected] = useState(currentSession)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [filesOpen, setFilesOpen] = useState(false)
  const [compact, setCompact] = useState(() => window.matchMedia('(max-width: 1199px)').matches)
  const [small, setSmall] = useState(() => window.matchMedia('(max-width: 760px)').matches)
  const filesOverlay = filesOpen && compact
  const [error, setError] = useState('')
  const [creating, setCreating] = useState(false)
  const createInFlight = useRef(false)
  const settingsNav = useRef<HTMLElement>(null)

  useEffect(() => {
    const nav = settingsNav.current
    if (!nav) return
    const revealCurrent = () => {
      const current = nav.querySelector<HTMLElement>('[aria-current="page"]')
      if (!current) return
      const row = nav.getBoundingClientRect(), tab = current.getBoundingClientRect()
      const left = tab.left < row.left ? tab.left - row.left : tab.right > row.right ? tab.right - row.right : 0
      if (left) nav.scrollBy({ left, behavior: 'auto' })
    }
    revealCurrent()
    const resize = new ResizeObserver(revealCurrent)
    resize.observe(nav)
    return () => resize.disconnect()
  }, [settingsTab, language])

  async function exitHost() {
    setStoppingHost(true)
    setStopHostError('')
    try {
      await stopHost(userId)
      onStopped()
    } catch (error) {
      setStoppingHost(false)
      setStopHostError(error instanceof APIError && error.status === 504
        ? 'Could not confirm the Host stopped. Try again to check its status.'
        : 'Could not stop your Host. Try again.')
    }
  }

  useEffect(() => {
    if (!hostReady) return
    const connection = new HostConnection(transcriptCache, (cursors, signal, opened, receive, traffic) =>
      readHostStream(userId, cursors, signal, opened, receive, traffic), event => browserEvents.receive(event), appCache, agents)
    const unsubscribeSummaries = transcriptCache.subscribe('@summaries', () => updateSummaries(version => version + 1))
    const stopAgents = agents.start()
    connection.start()
    const resume = () => connection.restart()
    const visible = () => { if (!document.hidden) connection.check() }
    window.addEventListener('desktop:resume', resume)
    window.addEventListener('online', resume)
    document.addEventListener('visibilitychange', visible)
    return () => { window.removeEventListener('desktop:resume', resume); window.removeEventListener('online', resume); document.removeEventListener('visibilitychange', visible); connection.stop(); stopAgents(); unsubscribeSummaries() }
  }, [hostReady, userId, transcriptCache, appCache, agents])

  useEffect(() => hostReady ? topics.start(transcriptCache) : undefined, [hostReady, topics, transcriptCache])
  useEffect(() => hostReady ? waiting.follow(transcriptCache) : undefined, [hostReady, waiting, transcriptCache])

  useEffect(() => {
    if (hostReady) return
    let active = true
    void openAccount(userId, initialLocale.current).then(({ mainSessionId }) => {
      if (active) {
        setMainSessionId(mainSessionId)
        setSelected(current => current ?? mainSessionId)
        setHostReady(true)
        setError('')
      }
    }, error => {
      if (active) {
        setError(accountStartError(error))
      }
    })
    return () => { active = false }
  }, [hostReady, hostAttempt, userId])

  useEffect(() => {
    if (hostReady) void prepare()
  }, [hostReady, userId])

  useEffect(() => {
    function pop() {
      const next = currentRoute()
      setRoute(next)
      if (next.section !== 'chats') { setDrawerOpen(false); return }
      setSettingsVersion(value => value + 1)
      setSelected(next.id ?? mainSessionId)
    }

    window.addEventListener('popstate', pop)
    return () => window.removeEventListener('popstate', pop)
  }, [hostReady, mainSessionId])

  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 761px)')
    function closeAtDesktop() {
      if (desktop.matches) setDrawerOpen(false)
      setSmall(!desktop.matches)
    }
    desktop.addEventListener('change', closeAtDesktop)
    return () => desktop.removeEventListener('change', closeAtDesktop)
  }, [])

  useEffect(() => {
    const layout = window.matchMedia('(max-width: 1199px)')
    function resize() { setCompact(layout.matches) }
    layout.addEventListener('change', resize)
    return () => layout.removeEventListener('change', resize)
  }, [])

  function closeDrawer() {
    setDrawerOpen(false)
    requestAnimationFrame(() => document.querySelector<HTMLElement>('.rail-links > button')?.focus())
  }

  function closeFiles() {
    setFilesOpen(false)
    requestAnimationFrame(() => document.querySelector<HTMLElement>('.navigation-rail [aria-controls="host-files"]')?.focus())
  }

  function toggleFiles() {
    if (filesOpen) {
      closeFiles()
      return
    }
    setDrawerOpen(false)
    setFilesOpen(true)
  }

  function choose(id?: string, revealChats = false) {
    const complete = () => {
      const path = id ? '/chat/' + id : '/'
      if (window.location.pathname !== path) window.history.pushState(null, '', path)
      setSelected(id)
      setRoute({ section: 'chats', id })
      setDrawerOpen(revealChats || (!small && !workspaceOpen && drawerOpen))
      if (workspaceOpen) {
        setSettingsVersion(value => value + 1)
      }
    }
    if (!workspaceOpen || settingsNavigationAllowed(complete)) complete()
  }

  function unavailable(id: string) {
    if (selected !== id) return
    if (id === mainSessionId) { setError('Could not load chats.'); return }
    const path = '/chat/' + id
    if (window.location.pathname === path) window.history.replaceState(null, '', '/')
    else if (window.history.state?.returnTo === path) {
      window.history.replaceState({ returnTo: '/' }, '', window.location.href)
    }
    topics.removed(id)
    choose(mainSessionId)
    setError('This chat is no longer available.')
  }

  const showSettings = () => openSettings('models')
  function openSettings(tab: SettingsTab, mail?: true) {
    if (section === 'settings') { setDrawerOpen(false); return }
    const complete = () => {
      const next: AppRoute = { section: 'settings', tab, ...(mail && { mail }) }
      window.history.pushState({ returnTo: address() }, '', routePath(next))
      setRoute(next)
      setDrawerOpen(false)
    }
    if (settingsNavigationAllowed(complete)) complete()
  }

  const openTab = (tab: SettingsTab) => section === 'settings' ? selectSettings(tab) : openSettings(tab)
  function showRequest(chat: string, id?: string, seq?: number) { setReveal(id ? { chat, id, seq } : undefined); if (chat !== talking && (workspaceOpen || selected !== chat)) choose(chat) }
  function openWaiting({ chat, request, signIn }: WaitingItem) {
    if (!signIn) { showRequest(chat, request); return }
    if (signIn.kind === 'server') { showPlugins(); return }
    if (signIn.kind === 'agent') setAgentAccount({ id: signIn.id })
    openTab(signIn.kind === 'agent' ? 'agents' : signIn.kind === 'connection' ? 'connections' : 'models')
  }
  const chatTitle = (id: string) => id === mainSessionId ? chief.called : topics.titleOf(id)

  function showPlugins() {
    const complete = () => {
      const returnTo = window.location.pathname
      window.history.pushState({ returnTo }, '', '/plugins')
      setRoute({ section: 'plugins' })
      setDrawerOpen(false)
    }
    if (section === 'plugins') { setSelectedPlugin(undefined); setDrawerOpen(false); return }
    if (settingsNavigationAllowed(complete)) complete()
  }

  function showTasks(topic?: string) {
    const complete = () => {
      const next: AppRoute = { section: 'tasks', ...(topic && { topic }) }
      window.history.pushState({ returnTo: address() }, '', routePath(next))
      setRoute(next)
      setDrawerOpen(false)
    }
    if (section !== 'tasks' && settingsNavigationAllowed(complete)) complete()
  }
  function showMemory(note?: string) {
    const complete = () => {
      const next: AppRoute = { section: 'memory', ...(note && { note }) }
      if (address() !== routePath(next)) window.history.pushState({ returnTo: address() }, '', routePath(next))
      setRoute(next); setDrawerOpen(false)
    }
    if (settingsNavigationAllowed(complete)) complete()
  }
  /** Changes which topic the goals or tasks on the screen are of. */
  function filter(topic?: string) {
    const next = { ...route, topic } as AppRoute
    window.history.replaceState(window.history.state, '', routePath(next))
    setRoute(next)
  }

  function showBoard(page: BoardPage, topic?: string) {
    const complete = () => {
      const next: AppRoute = { section: 'board', page, ...(topic && { topic }) }
      if (address() !== routePath(next)) window.history.pushState({ returnTo: address() }, '', routePath(next))
      setRoute(next); setDrawerOpen(false)
    }
    if (settingsNavigationAllowed(complete)) complete()
  }
  function ask(text: string, send = false, chat = mainSessionId) {
    setOutgoing({ session: chat, text, send })
    choose(chat)
  }
  const [appRequestFailed, setAppRequestFailed] = useState<string>(), openingDevelopment = useRef(false)
  /** Drafts a request for an app in the Development topic. The main chat does not take its place. */
  async function askForApp(text: string) {
    if (openingDevelopment.current) return
    openingDevelopment.current = true
    setAppRequestFailed(undefined)
    try {
      const chat = (await topics.development()).sessionId
      setOutgoing({ session: chat, text, send: false, others: [placeText(language, 'draft').trim(), t(goals[0].prompt)] })
      choose(chat)
    } catch { setAppRequestFailed(text) }
    finally { openingDevelopment.current = false }
  }

  function talkInApp(app: AppRow, text?: string) {
    if (!app.chat) return
    setAppTalk({ app: app.id, chat: app.chat })
    if (text) setOutgoing({ session: app.chat, text, send: true })
    if (appId !== app.id) showApps(app.id)
  }
  function showApps(id?: string) {
    const complete = () => {
      const path = routePath({ section: 'apps', id })
      if (window.location.pathname !== path) window.history.pushState({ returnTo: address() }, '', path)
      setRoute({ section: 'apps', id })
      setDrawerOpen(false)
      if (id) void appCache.visit(id).catch(() => {})
    }
    if (settingsNavigationAllowed(complete)) complete()
  }

 function toggleChats() {
    if (workspaceOpen) choose(selected || mainSessionId, true)
    else setDrawerOpen(value => !value)
  }

  function selectSettings(tab: SettingsTab) {
    if (section === 'settings' && tab === settingsTab && !mailOnly) return
    const complete = () => {
      const next: AppRoute = { section: 'settings', tab }
      window.history.replaceState(window.history.state, '', routePath(next))
      setRoute(next)
    }
    if (settingsNavigationAllowed(complete)) complete()
  }

  function closeSettings() {
    if (section === 'plugins' && selectedPlugin) { setSelectedPlugin(undefined); return }
    const complete = () => {
      const target = typeof window.history.state?.returnTo === 'string' ? window.history.state.returnTo : '/'
      window.history.replaceState(null, '', target)
      setNeedsModel(false)
      if (needsModel) setError('')
      const next = currentRoute()
      setRoute(next)
      if (next.section === 'chats') setSelected(next.id ?? mainSessionId)
      setSettingsVersion(value => value + 1)
      requestAnimationFrame(() => document.getElementById('account-menu-toggle')?.focus())
    }
    if (settingsNavigationAllowed(complete)) complete()
  }

  function markTitle(id: string, text: string) {
    // The main chat receives its initial model selection on the first send.
    if (id === mainSessionId) setSettingsVersion(value => value + 1)
    const clean = text.trim().replace(/\s+/g, ' ')
    const runes = Array.from(clean)
    const title = runes.length > 56 ? runes.slice(0, 55).join('') + '…' : clean
    if (!topics.titleOf(id)) topics.titled(id, title)
  }

  async function start(topic?: string) {
    if (createInFlight.current || !hostReady) throw new Error('Host unavailable')
    createInFlight.current = true
    setCreating(true)
    setError('')
    setNeedsModel(false)
    try {
      const { sessionId } = await createSession(userId, topic)
      topics.added({ sessionId, createdAt: new Date().toISOString(), topic })
      choose(sessionId)
      topics.refresh()
    } catch (error) {
      if (error instanceof APIError && error.message === 'model_default_required') {
        setError('Set up an endpoint and a default model before creating a chat.')
        setNeedsModel(true)
        setModelRequired(true)
      } else {
        setError('Could not confirm a new chat. Check the list before trying again.')
        topics.refresh()
      }
      throw error
    } finally {
      createInFlight.current = false
      setCreating(false)
    }
  }

  useEffect(() => {
    const create = () => { if (hostReady && !creating) void start().catch(() => {}) }
    window.addEventListener('desktop:new-chat', create)
    return () => window.removeEventListener('desktop:new-chat', create)
  })

  async function remove(row: SessionRow) {
    setError('')
    try {
      await archiveSession(userId, row.sessionId)
    } catch (error) {
      if (error instanceof APIError && ['session_has_schedule', 'session_busy'].includes(error.message)) {
        if (!window.confirm(t('Stop this chat and delete its active schedules? The chat history and files will be kept.'))) return false
        try {
          await archiveSession(userId, row.sessionId, true)
        } catch (stopError) {
          setError(errorDeleting(stopError))
          return false
        }
      } else if (!(error instanceof APIError && error.status === 404)) {
        setError(errorDeleting(error))
        return false
      }
    }
    topics.removed(row.sessionId)
    drafts.keep(userId + '/' + row.sessionId, undefined)
    transcriptCache.delete(row.sessionId)
    if (selected === row.sessionId) {
      if (workspaceOpen) {
        if (window.history.state?.returnTo === '/chat/' + row.sessionId) {
          window.history.replaceState({ returnTo: '/' }, '', window.location.href)
        }
        setSelected(mainSessionId)
      } else choose(mainSessionId)
    }
    return true
  }

  /** Its chats leave the list with it, so the one on the screen makes way for the main chat. */
  async function archive(topic: Topic) {
    const leaves = selected && topics.topicOf(selected) === topic.slug
    await topics.archive(topic.slug, true)
    if (leaves) choose(mainSessionId, drawerOpen)
  }
  const topicChat = (slug?: string) => topics.active().find(topic => topic.slug === slug)?.sessionId

  const headerActions = <><WorkingMenu chatTitle={chatTitle} onOpen={showRequest} /><WaitingMenu list={waiting} chatTitle={chatTitle} onOpen={openWaiting} /><button type="button" className="icon-button header-files" aria-label={t('File system')} title={t('File system')} disabled={!hostReady} aria-expanded={filesOpen} onClick={toggleFiles}><FolderOpen size={18} /></button><ThemeToggle /></>
  return (
    <AppCacheContext.Provider value={appCache}><TopicsContext.Provider value={topics}><PlacesContext.Provider value={topics}><AgentsContext.Provider value={agents}>
    <div className={'app' + (filesOpen ? ' app-files-open' : '') + (drawerOpen ? ' app-sidebar-open' : '') + (section === 'apps' ? ' app-apps' : '') + (talking ? ' app-talking' : '')}>
      <NavigationRail userId={userId} section={section} page={boardPage} onBoard={page => showBoard(page)} chatsOpen={drawerOpen} filesOpen={filesOpen} ready={hostReady} unread={anyUnread} stopping={stoppingHost} error={stopHostError}
        onChats={toggleChats} onTasks={() => showTasks()} onMemory={() => showMemory()} onApps={() => showApps()} onPlugins={showPlugins} onFiles={toggleFiles} onSettings={showSettings} onSignOut={onSignOut} onStop={() => void exitHost()} />
      <div className="sidebar-slot">
      <Sidebar waiting={waiting} cache={transcriptCache} mainChat={mainSessionId} selected={selected} creating={creating || !hostReady}
        filesOverlay={filesOverlay}
        error={error} needsModel={needsModel} drawerOpen={drawerOpen} onSettings={showSettings} onCreate={topic => { void start(topic).catch(() => {}) }} onChoose={id => choose(id)} onOpenApp={showApps}
        onDelete={remove} onRename={async (row, title) => {
          const updated = await renameSession(userId, row.sessionId, title)
          topics.titled(row.sessionId, updated.title)
        }} onArchive={archive} onClose={closeDrawer}
        onRetry={() => { setError(''); if (!hostReady) setHostAttempt(attempt => attempt + 1) }} />
      </div>
      {workspaceOpen && <main className={'model-settings' + (section === 'tasks' ? ' tasks-workspace' : boardPage ? ' board-pane' : '')} inert={(drawerOpen || talking !== undefined) && small || filesOverlay}>
        {section !== 'apps' && <WorkspaceHeader title={boardPage ? boardTitles[boardPage] : section === 'tasks' ? 'Tasks' : section === 'memory' ? 'Memory' : section === 'plugins' ? 'Plugin market' : 'Settings'} actions={headerActions} />}
        {section !== 'settings' && section !== 'plugins' ? <Page name={section + '/' + (boardPage ?? '')}>{boardPage ? hostReady && <BoardView key={boardPage} client={board} page={boardPage} topic={route.section === 'board' ? route.topic : undefined} onTopic={filter} ask={(text, send, topic) => ask(text, send, topicChat(topic))} /> : section === 'apps' ? <Apps waiting={waiting} onRequest={showRequest} onTalk={talkInApp} userId={userId} language={language} headerActions={headerActions} onAsk={text => void askForApp(text)} selectedId={appId} onSelect={showApps} request={appRequest} t={t} /> : section === 'tasks' ? <Tasks userId={userId} cache={transcriptCache} topic={route.section === 'tasks' ? route.topic : undefined} onTopic={filter} onChat={id => choose(id)} /> : section === 'memory' ? hostReady && <MemoryPage manager={memory} path={route.section === 'memory' ? route.note : undefined} onOpen={showMemory} /> : null}</Page> : <div key={section} className={section === 'plugins' ? 'model-settings-panel plugin-settings-panel page-enter' : 'model-settings-panel page-enter'}>
          <header className="settings-header">
            <div className="settings-header-actions">
              <button type="button" className="settings-back" onClick={closeSettings}><ArrowLeft size={17} /> {t(section === 'plugins' && selectedPlugin ? 'Plugin market' : parseRoute(window.history.state?.returnTo ?? '/').section !== 'chats' ? 'Back' : 'Back to chats')}</button>
            </div>
            {!(section === 'plugins' && selectedPlugin) && <h1>{t(section === 'plugins' ? 'Plugin market' : 'Settings')}</h1>}
          </header>
          {section === 'settings' && <nav ref={settingsNav} className="settings-nav" aria-label={t('Settings')}>
            <button type="button" aria-current={settingsTab === 'models' ? 'page' : undefined}
              onClick={() => selectSettings('models')}><SlidersHorizontal size={16} /> {t('Models')}</button>
            <button type="button" aria-current={settingsTab === 'language' ? 'page' : undefined}
              onClick={() => selectSettings('language')}><Languages size={16} /> {t('Language')}</button>
            <button type="button" aria-current={settingsTab === 'phone' ? 'page' : undefined}
              onClick={() => selectSettings('phone')}><Smartphone size={16} /> {t('Connect phone')}</button>
            <button type="button" aria-current={settingsTab === 'speech' ? 'page' : undefined} onClick={() => selectSettings('speech')}>{t('Speech')}</button>
            <button type="button" aria-current={settingsTab === 'web-search' ? 'page' : undefined}
              onClick={() => selectSettings('web-search')}><Globe size={16} /> {t('Web search')}</button>
            <button type="button" aria-current={settingsTab === 'connections' ? 'page' : undefined}
              onClick={() => selectSettings('connections')}><Plug size={16} /> {t('Connections')}</button>
            <button type="button" aria-current={settingsTab === 'agents' ? 'page' : undefined}
              onClick={() => selectSettings('agents')}><SquareTerminal size={16} /> {t('Agents')}</button>
            <button type="button" aria-current={settingsTab === 'channels' ? 'page' : undefined}
              onClick={() => selectSettings('channels')}><MessagesSquare size={16} /> {t('Channels')}</button>
            <button type="button" aria-current={settingsTab === 'proactive' ? 'page' : undefined}
              onClick={() => selectSettings('proactive')}><Sparkles size={16} /> {t('Proactive assistance')}</button>
            <button type="button" aria-current={settingsTab === 'personality' ? 'page' : undefined}
              onClick={() => selectSettings('personality')}><UserRoundPen size={16} /> {t('Personality')}</button>
            <button type="button" aria-current={settingsTab === 'companion' ? 'page' : undefined}
              onClick={() => selectSettings('companion')}><Bot size={16} /> {t('Design your Kami')}</button>
            {imageGenerationSettingsEnabled && <button type="button" aria-current={settingsTab === 'image-generation' ? 'page' : undefined}
              onClick={() => selectSettings('image-generation')}><Image size={16} /> {t('Image generation')}</button>}
          </nav>}
          <div className="settings-content">
            <Page name={section + '/' + (settingsTab ?? '')}>{settingsTab === 'models' ? <Models userId={userId} /> : section === 'plugins' ? <Plugins userId={userId} cache={transcriptCache} selected={selectedPlugin} onSelect={setSelectedPlugin} />
              : settingsTab === 'personality' ? hostReady && <Personality calls={board.calls} />
              : settingsTab === 'companion' ? <DesignKami t={t} onIntroduction={() => setMeeting('again')} />
              : settingsTab === 'language' ? <Language />
              : settingsTab === 'speech' ? <Speech userId={userId} />
              : settingsTab === 'proactive' ? <Proactive userId={userId} onModels={() => selectSettings('models')} />
              : settingsTab === 'connections' ? hostReady && <Connections userId={userId} cache={transcriptCache} mail={mailOnly} onAll={() => selectSettings('connections')} />
              : settingsTab === 'agents' ? hostReady && <Agents focus={agentAccount} />
              : settingsTab === 'channels' ? hostReady && <Channels userId={userId} />
              : settingsTab === 'phone' ? <PhonePairing userId={userId} />
              : settingsTab === 'web-search' || settingsTab === 'image-generation' ? <ToolProviders key={settingsTab} userId={userId} page={settingsTab} /> : null}</Page>
          </div>
        </div>}
      </main>}
      {appRequestFailed !== undefined ? <div className="preparation-banner" role="alert">
        <span>{t('Could not open the Development topic. Try again.')}</span>
        <button type="button" className="text-button" onClick={() => void askForApp(appRequestFailed)}>{t('Retry')}</button>
        <button type="button" className="icon-button" aria-label={t('Dismiss')} title={t('Dismiss')} onClick={() => setAppRequestFailed(undefined)}><X size={16} /></button>
      </div> : hostReady && ((preparingPlugins && section === 'plugins') || prepareError) && <div className="preparation-banner" role="status">
        <span>{t(preparingPlugins ? 'Preparing browser and Office capabilities…' : 'Some plugins could not be prepared.')}</span>
        {prepareError && <button className="text-button" onClick={() => void prepare()}>{t('Retry')}</button>}
        {section !== 'plugins' && <button className="text-button" onClick={showPlugins}>{t('View plugins')}</button>}
        {prepareError && <button className="icon-button" aria-label={t('Dismiss')} title={t('Dismiss')} onClick={() => setPrepareError(false)}><X size={16} /></button>}
      </div>}
      {modelRequired && <ModelRequiredDialog onClose={() => setModelRequired(false)} onSettings={() => { setModelRequired(false); showSettings() }} />}
      {meeting && <Introduction starters={meeting === 'first'} close={(prompt, app) => { setMeeting(undefined); if (prompt) app ? void askForApp(prompt) : ask(prompt) }} />}
      {hostReady && <Chat reveal={reveal} revealTaken={revealTaken} onNewcomer={greet} outgoing={outgoing} outgoingTaken={() => setOutgoing(undefined)} browserEvents={browserEvents} onOpenApp={showApps} onGoals={topic => showBoard('goals', topic)} onTasks={showTasks} onNote={showMemory} onShow={showRequest} onClosePanel={talking ? () => { setAppTalk(undefined); requestAnimationFrame(() => document.querySelector<HTMLElement>('.app-actions > summary')?.focus()) } : undefined} hidden={workspaceOpen && !talking} userId={userId} cache={transcriptCache} settingsVersion={settingsVersion} onSettings={showSettings} onConnections={() => openSettings('connections')} onMail={() => openSettings('connections', true)} onApp={prompt => void askForApp(prompt)} isMain={(talking ?? selected) === mainSessionId} drawerOpen={drawerOpen && small} filesOverlay={filesOverlay} headerActions={headerActions} key={talking ?? selected ?? 'welcome'} id={talking ?? selected}
        onOpenMenu={toggleChats} onAccepted={(id, text) => { markTitle(id, text); if (appId && id === talking) appCache.expectChange(appId) }} onUnavailable={unavailable} onTitleRefresh={topics.refresh} />}
      {hostReady && <HostFiles userId={userId} open={filesOpen} overlay={filesOverlay} onClose={closeFiles} />}
    </div></AgentsContext.Provider></PlacesContext.Provider></TopicsContext.Provider></AppCacheContext.Provider>
  )
}
