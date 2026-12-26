import { BrowserEvents } from '../frontend/src/browser/store'
import { MobileAppMedia, AppMediaViewer } from './src/appMedia'
import { Introduction } from './src/Introduction'
import { ChiefProvider, ChiefBit, onAppShown, useChief } from './src/Bit'
import { useChiefAccount } from '../frontend/src/bots/chief'
import { COLOURS } from '../frontend/src/bots/bits'
import { mobileAppCache } from './src/apps/mobile'
import { AppCacheContext } from '../frontend/src/apps/cacheContext'
import { TopicsManager } from '../frontend/src/topics/TopicsManager'
import { TopicsContext } from '../frontend/src/topics/useTopics'
import { PlacesContext } from '../frontend/src/apps/placesContext'
import { MessageIds } from '../frontend/src/chat/drafts'
import { languages, LocaleProvider, useLocale } from './src/locale'
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { AppState, Animated, Easing, Keyboard, KeyboardAvoidingView, Platform, Pressable, ScrollView, StyleSheet, Text, View, useWindowDimensions, BackHandler } from 'react-native'
import { StatusBar } from 'expo-status-bar'
import { File, Paths } from 'expo-file-system'
import { SafeAreaProvider, useSafeAreaInsets } from 'react-native-safe-area-context'
import { Goal as GoalIcon, Languages, LayoutGrid, Lightbulb, Eye, EyeOff, LogIn, MessageCircle, Newspaper, Server } from 'lucide-react-native'
import { Controller, ApiError, askServer, problem, normalizeProfile, normalizeServer, type Profile } from './src/api'
import { clearSession, loadSession, saveSession, type Session } from './src/session'
import { signInError } from '../frontend/src/signInError'
import { reachServer } from './src/signIn/address'
import type { Pairing } from './src/signIn/pairing'
import { ScanForm, SignInTabs, StringForm, type SignInMethod } from './src/signIn/SignInMethods'
import { isSignInText, signInText, SignInProblem } from './src/signIn/strings'
import { Chat, type Outgoing, type Reveal } from './src/Chat'
import { BoardScreen } from './src/board/Board'
import { MemorySheet } from './src/memory/Memory'
import { memoryApi } from '../frontend/src/memory/memory'
import { MemoryManager } from '../frontend/src/memory/MemoryManager'
import { boardApi, type BoardPage } from '../frontend/src/board/board'
import { splitReplies } from '../frontend/src/chat/replies'
import { dark } from './src/theme'
import { AppMarket } from './src/AppMarket'
import { Apps } from './src/Apps'
import { OpenApps } from './src/apps/OpenApps'
import { WorkspaceSidebar } from './src/WorkspaceSidebar'
import { WorkspaceMenuButton } from './src/WorkspaceMenuButton'
import { useWorkspaceDrawer } from './src/useWorkspaceDrawer'
import { WorkspaceGestureBlockContext } from './src/WorkspaceGestures'
import { LanguageSheet } from './src/LanguageSheet'
import { Me, type LeaveGuard, type MePage, type Section } from './src/Me'
import { TranscriptCache } from '../frontend/src/chat/transcriptCache'
import { HostConnection } from '../frontend/src/chat/hostConnection'
import { messageText } from '../frontend/src/chat/transcript'
import { AgentsManager } from '../frontend/src/agents/AgentsManager'
import { AgentsContext } from '../frontend/src/agents/useAgents'
import { WaitingList, type WaitingItem } from '../frontend/src/agents/waiting'
import { agentCalls } from '../frontend/src/api/agentCalls'
import { useStable } from '../frontend/src/useStable'
import type { AgentsFocus } from './src/agents/Agents'
import { Bell, BellContext } from './src/agents/Bell'
import { noticeTarget, whenWaiting } from './src/agents/notices'
import { resumeSignIn } from './src/agents/resume'
import { signInNote } from './src/agents/signInNote'
import { sender } from './src/connections/shared'
import { BackgroundWork } from './src/backgroundWork'
import { trackBackgroundWork, turnNotifier } from './src/turnNotifier'
import { accent, Ambient, Button, edge, Field, Hint, ink, muted, Panel, s, useReducedMotion } from './src/ui'

const profileFile = new File(Paths.document, 'controller-profile.json')

function saveProfile(profile: Profile, autoConnect: boolean) {
  try {
    if (!profileFile.exists) profileFile.create()
    profileFile.write(JSON.stringify({ ...profile, autoConnect }))
  } catch {}
}


function connectionError(error: unknown) {
  if (error instanceof SignInProblem) return error.message
  if (error instanceof ApiError && error.code === 'legacy_account_settings') return problem(error)
  const message = error instanceof Error ? error.message : ''
  if (/[\u4e00-\u9fff]/.test(message)) return message
  // The server answered with a reason; anything else is a connection problem.
  return error instanceof ApiError && error.code ? signInError(error) : '无法连接。请确认地址、账号和网络，并检查 Controller 是否已启动。'
}

const tabs = [
  { id: 'chat', label: '聊天', Icon: MessageCircle }, { id: 'apps', label: 'Apps', Icon: LayoutGrid }, { id: 'feed', label: 'Feed', Icon: Newspaper }, { id: 'ideas', label: 'Ideas', Icon: Lightbulb },
  { id: 'goals', label: 'Goals', Icon: GoalIcon },
] as const
type Tab = 'chat' | 'me'
type Pane = { apps?: boolean; app?: string; market?: boolean; board?: BoardPage; /** Whose goals are shown. */ topic?: string }

export default function App() {
  return <SafeAreaProvider><StatusBar style={dark ? 'light' : 'dark'} /><LocaleProvider><ChiefProvider><Main /></ChiefProvider></LocaleProvider></SafeAreaProvider>
}

/** The address in full, or nothing while it is empty or incomplete. */
function completeServer(draft: string) {
  try { return normalizeServer(draft) } catch { return '' }
}

function Main() {
  const { language, t } = useLocale()
  const inset = useSafeAreaInsets()
  const [fields, setFields] = useState<Profile>({ server: '', account: '' })
  const [password, setPassword] = useState('')
  const [passwordShown, setPasswordShown] = useState(false)
  const [create, setCreate] = useState(false)
  const [session, setSession] = useState<Session>()
  const [api, setApi] = useState<Controller>()
  const [busy, setBusy] = useState(false)
  const [restoring, setRestoring] = useState(true)
  const [error, setError] = useState('')
  const [languageOpen, setLanguageOpen] = useState(false)
  // Android password managers may guess that the address is the user name, even
  // with autofill off. So its field is only there until the account or password
  // is focused, whatever it holds; a tap on the address shown instead reopens it.
  const [serverView, setServerView] = useState<'new' | 'editing' | 'shown'>('new')
  // A phone that was signed in before goes on with its account.
  const [method, setMethod] = useState<SignInMethod>(() => profileFile.exists ? 'manual' : 'scan')
  const { look } = useChief()

  useEffect(() => {
    let active = true
    async function restore() {
      try {
        const known = await loadSession()
        if (active) setSession(known)
        if (!profileFile.exists) return
        const saved = JSON.parse(await profileFile.text())
        const profile = normalizeProfile(saved)
        if (!active) return
        setFields(profile)
        setServerView('shown')
        if (saved.autoConnect === false || known?.userId !== profile.account) return
        try { await open(profile, known, () => active) }
        catch (error) { if (active) failed(error) }
      } catch {} finally {
        if (active) setRestoring(false)
      }
    }
    void restore()
    return () => { active = false }
  }, [])

  function failed(error: unknown) {
    if (error instanceof ApiError && error.code === 'sign_in_required') setSession(undefined)
    setError(connectionError(error))
  }
  async function open(profile: Profile, session: Session, wanted = () => true) {
    const controller = new Controller(profile, session)
    await controller.connect(language)
    if (!wanted()) return
    controller.onSignedOut = () => {
      turnNotifier?.stopWatching?.()
      setSession(undefined)
      setError('You were signed out. Sign in again.')
      setApi(undefined)
    }
    saveProfile(profile, true)
    setFields(profile)
    setServerView('shown')
    setLanguageOpen(false)
    setPassword('')
    setCreate(false)
    setApi(controller)
  }
  // The password is only needed once. The server's address may change, for
  // example away from home, without signing in again.
  const known = !create && session?.userId === fields.account.trim() ? session : undefined
  async function connect() {
    setError('')
    setBusy(true)
    try {
      const profile = normalizeProfile({ ...fields, server: await reachServer(fields.server, askServer) })
      let current = known
      if (!current) {
        current = await Controller.signIn(profile, password, create)
        await keep(profile, current)
      }
      await open(profile, current)
    } catch (error) {
      failed(error)
    } finally { setBusy(false) }
  }
  async function pair({ server: address, code }: Pairing) {
    setError('')
    setBusy(true)
    try {
      const server = normalizeServer(await reachServer(address, askServer))
      const current = await Controller.redeem(server, code)
      const profile = normalizeProfile({ server, account: current.userId })
      await keep(profile, current)
      // The code is used up. If the Host fails to start, the account can still continue.
      setFields(profile)
      setServerView('shown')
      setMethod('manual')
      await open(profile, current)
    } catch (error) {
      failed(error)
    } finally { setBusy(false) }
  }
  /** Keeps a new session, even if the Host then fails to start. */
  async function keep(profile: Profile, current: Session) {
    await saveSession(current).catch(() => {})
    saveProfile(profile, true)
    setSession(current)
    setCreate(false)
  }
  function leave(controller: Controller) {
    controller.onSignedOut = undefined
    saveProfile(controller.profile, false)
    turnNotifier?.stopWatching?.()
    setApi(undefined)
  }
  function signOut(controller: Controller) {
    leave(controller)
    setSession(undefined)
    void clearSession().catch(() => {})
    void controller.signOut().catch(() => {})
  }
  const ready = !!fields.server.trim() && !!fields.account.trim() && (!!known || password.length >= (create ? 8 : 1))

  const connecting = busy || restoring && !!fields.server
  // Kami waves hello, follows along while you type, and droops when it goes wrong.
  const mood = connecting ? 'working' : error ? 'blocked' : password || fields.account && !known ? 'thinking' : 'waiting'
  function edit(next: Partial<Profile>) { setFields(old => ({ ...old, ...next })); setError('') }

  return <View style={styles.app}>
    <Ambient />
    {api ? <Workspace key={api.profile.server + '/' + api.profile.account} api={api} signOut={() => signOut(api)} onStopped={() => leave(api)} /> : <KeyboardAvoidingView style={styles.app} behavior="padding">
      <ScrollView keyboardShouldPersistTaps="handled" style={{ backgroundColor: COLOURS[look.colour][0] + '24' }} contentContainerStyle={[styles.connect, { paddingTop: inset.top + 6, paddingBottom: Math.max(inset.bottom, 20) }]}>
        <Pressable accessibilityRole="button" accessibilityLabel={t('语言')} accessibilityState={{ expanded: languageOpen }}
          style={({ pressed }) => [styles.languageButton, pressed && s.pressed]} onPress={() => { Keyboard.dismiss(); setLanguageOpen(true) }}>
          <Languages size={16} color={muted} />
          <Text style={s.caption}>{languages.find(item => item.id === language)?.name}</Text>
        </Pressable>
        <View style={{ flex: 1 }} />
        <ChiefBit state={mood} size={170} style={styles.greeter} />
        <Panel style={styles.connectCard}>
          <Text accessibilityRole="header" style={styles.connectHeading}>{create && method === 'manual' ? t('Create an account') : t('Sign in to Kami')}</Text>
          <SignInTabs value={method} disabled={connecting} onChange={next => { Keyboard.dismiss(); setMethod(next); setError('') }} />
          {method === 'scan' ? <ScanForm busy={connecting} onPairing={pairing => void pair(pairing)} onEdit={() => setError('')} />
            : method === 'string' ? <StringForm busy={connecting} onPairing={pairing => void pair(pairing)} onEdit={() => setError('')} />
            : <View style={styles.manualForm}>
              {serverView === 'shown' ? <View style={styles.server}>
                <Server size={16} color={muted} />
                {completeServer(fields.server) ? <>
                  <Text style={styles.serverName} numberOfLines={2}>{completeServer(fields.server).replace(/^https?:\/\//, '')}</Text>
                  <Pressable accessibilityRole="button" disabled={connecting} hitSlop={8} onPress={() => setServerView('editing')}><Text style={styles.serverChange}>{t('Change server')}</Text></Pressable>
                </> : <Pressable accessibilityRole="button" accessibilityLabel={t('服务器地址')} accessibilityValue={{ text: fields.server }} disabled={connecting} hitSlop={8} style={{ flexShrink: 1 }} onPress={() => setServerView('editing')}>
                  <Text style={styles.serverChange} numberOfLines={2}>{fields.server.trim() || t('服务器地址')}</Text>
                </Pressable>}
              </View> : <View style={{ gap: 6 }}>
                <Field label={t('服务器地址')} keyboardType="url" autoCorrect={false} autoComplete="off" textContentType="none" importantForAutofill="no" autoFocus={serverView === 'editing'} editable={!connecting} value={fields.server}
                  placeholder="http://192.168.1.10:8080" onChangeText={server => edit({ server })} />
                <Text style={s.meta}>{t('The address of the computer that runs Kami')}</Text>
              </View>}
              <Field label={t('账号')} autoComplete={create ? 'username-new' : 'username'} textContentType="username" importantForAutofill="yes" autoCorrect={false} editable={!restoring && !busy} value={fields.account} onFocus={() => setServerView('shown')}
                onChangeText={account => edit({ account })} />
              {!known && !restoring && <View>
                <Field key={create ? 'new' : 'current'} label={t('Password')} secureTextEntry={!passwordShown} autoComplete={create ? 'new-password' : 'current-password'} textContentType={create ? 'newPassword' : 'password'}
                  importantForAutofill="yes" autoCorrect={false} maxLength={256} editable={!busy} value={password} onFocus={() => setServerView('shown')} style={{ paddingRight: 52 }}
                  placeholder={create ? t('At least 8 characters') : undefined} returnKeyType="go" onSubmitEditing={() => { if (ready && !busy) void connect() }} onChangeText={value => { setPassword(value); setError('') }} />
                <Pressable accessibilityRole="button" accessibilityLabel={t(passwordShown ? 'Hide password' : 'Show password')} onPress={() => setPasswordShown(!passwordShown)} style={styles.reveal}>
                  {passwordShown ? <EyeOff size={19} color={muted} /> : <Eye size={19} color={muted} />}
                </Pressable>
              </View>}
              <Button label={connecting ? t('正在连接…') : known ? t('Continue as {name}', { name: known.userId }) : create ? t('Create account') : t('Sign in')} primary onPress={() => connect()}
                busy={connecting} disabled={restoring || !ready}><LogIn color="white" size={18} /></Button>
              {!known && <Pressable accessibilityRole="button" onPress={() => { setCreate(!create); setError('') }} disabled={restoring || busy}
                style={{ alignSelf: 'center', paddingVertical: 10, paddingHorizontal: 12 }}>
                <Text style={s.caption}>{create ? t('I already have an account') : t('Create an account')}</Text>
              </Pressable>}
            </View>}
          <Hint error>{isSignInText(error) ? signInText(language, error) : t(error, { name: fields.account.trim() })}</Hint>
        </Panel>
        <View style={{ flex: 1.4 }} />
      </ScrollView>
      {languageOpen && <LanguageSheet onClose={() => setLanguageOpen(false)} />}
    </KeyboardAvoidingView>}
  </View>
}

function Workspace({ api, signOut, onStopped }: { api: Controller; signOut: () => void; onStopped: () => void }) {
  const [appCache] = useState(() => mobileAppCache(api))
  const changeMessageIds = useRef(new MessageIds()).current
  const [browserEvents] = useState(() => new BrowserEvents(input => api.request('/v1/host/plugins/streams/request', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) })))
  const [transcriptCache] = useState(() => new TranscriptCache((id, sid, seq, replay, time) => { void appCache.shown(id, sid, seq, replay, time).catch(() => {}) }))
  const [topics] = useState(() => new TopicsManager((path, options) => api.request(path, options)))
  const [memory] = useState(() => new MemoryManager(memoryApi((path, options) => api.request(path, options)))), [memoryOpen, setMemoryOpen] = useState(false)
  useEffect(() => topics.start(transcriptCache), [topics, transcriptCache])
  const anyUnread = useSyncExternalStore(topics.subscribe, topics.anyUnread)
  const [agents] = useState(() => new AgentsManager(agentCalls(sender(api)), () => AppState.currentState === 'active'))
  const [waiting] = useState(() => new WaitingList(() => api.waiting()))
  useEffect(() => agents.start(), [agents])
  useEffect(() => waiting.follow(transcriptCache), [waiting, transcriptCache])
  const { t, language } = useLocale()
  if (appCache.media) appCache.media.translate = t
  const inset = useSafeAreaInsets()
  const { width } = useWindowDimensions()
  const reduced = useReducedMotion()
  const [tab, setTab] = useState<Tab>('chat')
  const [appId, setAppId] = useState<string>()
  useEffect(() => appCache.subscribe('@apps', () => setAppId(current => current && appCache.isDeleted(current) ? undefined : current)), [appCache])
  const [appMarketOpen, setAppMarketOpen] = useState(false)
  // The Apps list stays open under an app or the market opened from it.
  const [appsOpen, setAppsOpen] = useState(false)
  const [board, setBoard] = useState<BoardPage>(), [goalsTopic, setGoalsTopic] = useState<string>(), [tasksTopic, setTasksTopic] = useState<string>()
  const [meeting, setMeeting] = useState(false)
  const chief = useChief(), called = useRef(chief.called)
  called.current = chief.called
  const boardCalls = useMemo(() => boardApi((path, options) => api.request(path, options)), [api])
  useChiefAccount(api.profile.server + '/' + api.profile.account, boardCalls, true, onAppShown)
  const [newcomer, setNewcomer] = useState(false)
  const greet = useCallback(() => setNewcomer(true), [])
  // The account knows whether its user has met Kami, perhaps on another device.
  useEffect(() => {
    if (!newcomer || chief.account === 'away' || chief.account === 'loading') return
    setNewcomer(false)
    if (!chief.introduced) setMeeting(true)
  }, [newcomer, chief.account, chief.introduced])
  const [outgoing, setOutgoing] = useState<Outgoing>()
  const [reveal, setReveal] = useState<Reveal>(), revealTaken = useCallback(() => setReveal(undefined), [])
  // It may have been answered meanwhile, and must not pull the chat about later. An old message takes longer to reach.
  useEffect(() => {
    if (!reveal) return
    const timer = setTimeout(revealTaken, reveal.seq === undefined ? 10_000 : 60_000)
    return () => clearTimeout(timer)
  }, [reveal, revealTaken])
  // The chat pane shows one page at a time; with nothing chosen it is the chat.
  const showPane = useCallback((pane: Pane = {}) => {
    setAppsOpen(!!pane.apps); setAppId(pane.app); setAppMarketOpen(!!pane.market); setBoard(pane.board); setGoalsTopic(pane.topic)
  }, [])
  const openApp = useCallback((id: string) => { setAppId(id); void appCache.visit(id).catch(() => {}) }, [appCache])
  const closeApp = useCallback(() => setAppId(undefined), [])
  const closeApps = useCallback(() => setAppsOpen(false), [])
  // An open app fills the screen: its title bar has the way back.
  const appOnScreen = !!appId && tab === 'chat'
  const [gestureBlocks, setGestureBlocks] = useState(0)
  const blockWorkspaceGestures = useCallback((change: number) => setGestureBlocks(value => Math.max(0, value + change)), [])
  const sidebarWidth = Math.max(250, Math.min(width * .8, 370))
  const { visible: navigationVisible, isOpen: navigationOpen, motion: navigationMotion, open: openNavigation, close: closeNavigation, panHandlers } = useWorkspaceDrawer(sidebarWidth, tab === 'chat' && gestureBlocks === 0, reduced, !appId)
  useEffect(() => {
    if (!navigationVisible) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => { closeNavigation(); return true })
    return () => listener.remove()
  }, [navigationVisible, reduced])

  const [mePage, setMePage] = useState<MePage>('tasks')
  const [returnToChat, setReturnToChat] = useState(false)
  const leaveGuard = useRef<LeaveGuard | undefined>(undefined)
  const [keyboard, setKeyboard] = useState(false)
  useEffect(() => {
    const shown = Keyboard.addListener(Platform.OS === 'ios' ? 'keyboardWillShow' : 'keyboardDidShow', () => setKeyboard(true))
    const hidden = Keyboard.addListener(Platform.OS === 'ios' ? 'keyboardWillHide' : 'keyboardDidHide', () => setKeyboard(false))
    return () => { shown.remove(); hidden.remove() }
  }, [])
  const [section, setSection] = useState<Section | null>(null), [agentsFocus, setAgentsFocus] = useState<AgentsFocus>()
  const [session, setSession] = useState<string | undefined>(api.mainSessionId)
  const [lookupError, setLookupError] = useState(false)
  const [lookupAttempt, setLookupAttempt] = useState(0)
  const pagePosition = useRef(new Animated.Value(0)).current
  const barWidth = Math.min(width - 32, 400)
  const itemWidth = (barWidth - 12) / tabs.length
  const page = appId || appMarketOpen || appsOpen ? 'apps' : board ?? 'chat'
  const selected = tab === 'me' ? undefined : page
  const selectedIndex = tabs.findIndex(item => item.id === selected)
  const pillPosition = useRef(new Animated.Value(0)).current
  useEffect(() => {
    if (selectedIndex < 0) return
    const animation = Animated.timing(pillPosition, { toValue: selectedIndex, duration: reduced ? 0 : 220, easing: Easing.out(Easing.cubic), useNativeDriver: true })
    animation.start()
    return () => animation.stop()
  }, [selectedIndex, reduced, pillPosition])
  useEffect(() => {
    const animation = Animated.timing(pagePosition, {
      toValue: tab === 'me' ? 1 : 0,
      duration: reduced ? 0 : 280,
      easing: Easing.inOut(Easing.cubic),
      useNativeDriver: true,
    })
    animation.start()
    return () => animation.stop()
  }, [tab, reduced, pagePosition])

  /** Asks first if something on the page is not saved. */
  function leaveTo(show: () => void) { if (leaveGuard.current) leaveGuard.current(show); else show() }
  function showChat(id: string) { leaveTo(() => { setSection(null); setTab('chat'); showPane(); setSession(id) }) }
  function showSettings(next: Section, focus?: AgentsFocus) {
    leaveTo(() => { Keyboard.dismiss(); setTab('me'); setMePage('settings'); setAgentsFocus(focus); setSection(next); setReturnToChat(true) })
  }
  function showRequest(chat: string, id?: string, seq?: number) { setReveal(id ? { chat, id, seq } : undefined); showChat(chat) }
  function showSignIn({ kind, id }: Pick<NonNullable<WaitingItem['signIn']>, 'kind' | 'id'>) {
    if (kind === 'server') openPlugins()
    else showSettings(kind === 'agent' ? 'agents' : kind === 'connection' ? 'connections' : 'models', kind === 'agent' ? { account: id } : undefined)
  }
  const openWaiting = (item: WaitingItem) => item.signIn ? showSignIn(item.signIn) : showRequest(item.chat, item.request)
  const looking = useRef<() => void>(undefined)
  const openNotice = useStable((key?: string | null) => {
    const target = noticeTarget(key)
    if (!target) return
    setMemoryOpen(false) // The sheet would cover what opens. An unsaved edit stays in the manager.
    looking.current?.()
    if (target.signIn) { showSignIn(target.signIn); return }
    if (target.message) { showRequest(target.chat, target.message, target.seq); return }
    showChat(target.chat)
    looking.current = whenWaiting(waiting, target.chat, id => setReveal({ chat: target.chat, id }))
  })
  useEffect(() => () => looking.current?.(), [])
  const returnToSignIn = useStable((attempt: string) => showSettings('agents', { attempt }))
  useEffect(() => resumeSignIn(agents, signInNote, returnToSignIn), [agents, returnToSignIn])

  useEffect(() => {
    const connection: HostConnection = new HostConnection(transcriptCache, (cursors, signal, opened, receive, traffic) =>
      api.hostStream(cursors, signal, opened, receive, traffic), event => browserEvents.receive(event), appCache, agents)
    const work: BackgroundWork = new BackgroundWork({
      notifier: turnNotifier, chats: transcriptCache, connection, waiting,
      text: { working: t('Generating…'), ready: t('Reply ready'), waiting: t('助手需要你的确认'), signIn: t('Sign-in needed') },
      name: () => called.current,
      chatReply: id => {
        const last = transcriptCache.get(id)?.transcript.messages.findLast(message => message.role === 'assistant')
        return last ? splitReplies(messageText(last)).text.trim().slice(0, 500) : ''
      },
    })
    trackBackgroundWork(work)
    // Only messages that arrive after this point need an Android notification.
    const caughtUp = () => { void boardCalls.latestNotice().then(({ latest }) => turnNotifier?.noticed?.(latest)).catch(() => {}) }
    turnNotifier?.watch?.(api.profile.server, api.profile.account, api.session.token)
    caughtUp()
    const openFromNotification = () => openNotice(turnNotifier?.takeOpened())
    if (AppState.currentState !== 'background') connection.start()
    openFromNotification()
    const listener = AppState.addEventListener('change', state => {
      if (state === 'background') { work.leave(); caughtUp() }
      else if (state === 'active') { work.enter(); caughtUp(); openFromNotification() }
    })
    return () => { listener.remove(); trackBackgroundWork(); work.dispose() }
  }, [api, boardCalls, transcriptCache, browserEvents, appCache, agents, waiting, openNotice, t])

  const [preparation, setPreparation] = useState<'running' | 'failed' | ''>('running')
  async function prepare() {
    setPreparation('running')
    try { await api.preparePlugins(); setPreparation('') }
    catch { setPreparation('failed') }
  }
  useEffect(() => { void prepare() }, [api])

  function unavailable(id: string) {
    if (session !== id) return
    if (id === api.mainSessionId) { setLookupError(true); return }
    topics.removed(id)
    setSession(api.mainSessionId)
  }

  function activate(next: Tab) {
    if (next === tab) return
    Keyboard.dismiss()
    const change = () => {
      setSection(null)
      setTab(next)
    }
    if (tab === 'me' && leaveGuard.current) leaveGuard.current(change)
    else change()
  }
  useEffect(() => {
    if (tab !== 'me' || mePage === 'plugins') return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => { activate('chat'); return true })
    return () => listener.remove()
  }, [tab, mePage])
  useEffect(() => {
    if (tab !== 'chat' || !board || navigationVisible) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => { showPane(); return true })
    return () => listener.remove()
  }, [tab, board, navigationVisible, showPane])
  function choosePage(id: typeof tabs[number]['id']) {
    const change = () => showPane(id === 'chat' ? {} : id === 'apps' ? { apps: true } : { board: id })
    setReturnToChat(false)
    if (tab === 'chat') { Keyboard.dismiss(); change(); return }
    if (leaveGuard.current) leaveGuard.current(() => { setSection(null); setTab('chat'); change() })
    else { setSection(null); setTab('chat'); change() }
  }
  function ask(text: string, send = false, chat = api.mainSessionId) {
    setSession(chat)
    setOutgoing({ session: chat, text, send })
    showPane()
  }
  function requestAppChange(id: string, text: string) {
    return appCache.requestChange(id, text, async (content, chat) => {
      const key = 'app:' + id, messageId = changeMessageIds.next(key, content, [])
      try { await api.send(chat, content, [], messageId) }
      catch (error) { changeMessageIds.failed(key, messageId, content, []); throw error }
    })
  }
  /** Shows the notes over the page that is open, which is there again when they are closed. */
  function showMemory(note = '') { Keyboard.dismiss(); memory.open(note); setMemoryOpen(true) }
  const topicChat = (slug?: string) => topics.active().find(topic => topic.slug === slug)?.sessionId
  function showTasks(topic: string) { activate('me'); setTasksTopic(topic); setMePage('tasks'); setReturnToChat(true) }
  function openModelSettings() { activate('me'); setMePage('settings'); setSection('models'); setReturnToChat(true) }
  function openConnections() { activate('me'); setMePage('settings'); setSection('connections'); setReturnToChat(true) }
  function openPlugins() { activate('me'); setSection(null); setMePage('plugins'); setReturnToChat(true) }
  const bottomInset = keyboard ? Platform.OS === 'ios' ? Math.max(inset.bottom, 8) : 8 : Math.max(inset.bottom, 12) + 76

  return <WorkspaceGestureBlockContext.Provider value={blockWorkspaceGestures}><AppCacheContext.Provider value={appCache}><TopicsContext.Provider value={topics}><PlacesContext.Provider value={topics}><AgentsContext.Provider value={agents}><BellContext.Provider value={{ api, list: waiting, onOpen: openWaiting, onTask: showRequest, onChat: showChat }}>{meeting && <Introduction close={prompt => { setMeeting(false); if (prompt) { activate('chat'); ask(prompt) } }} />}{memoryOpen && <MemorySheet manager={memory} close={() => setMemoryOpen(false)} />}<KeyboardAvoidingView {...panHandlers} style={[styles.app, { overflow: 'hidden', backgroundColor: '#fafafa' }]} behavior="padding">
    <Animated.View collapsable={false} pointerEvents={navigationOpen ? 'auto' : 'none'} accessibilityElementsHidden={!navigationVisible} importantForAccessibility={navigationVisible ? 'auto' : 'no-hide-descendants'} style={{ position: 'absolute', top: 0, bottom: 0, left: 0, width: sidebarWidth, opacity: navigationMotion, transform: [{ translateX: navigationMotion.interpolate({ inputRange: [0, 1], outputRange: [-16, 0] }) }] }}>
      <WorkspaceSidebar waiting={waiting} api={api} cache={transcriptCache} active={navigationOpen} selectedChat={session} selectedApp={appId} selectedMarket={appMarketOpen} topInset={inset.top} bottomInset={inset.bottom}
        close={closeNavigation} onMarket={() => showPane({ market: true })} onLibrary={() => showPane({ board: 'library' })} onSettings={() => { setMePage('settings'); setReturnToChat(true); activate('me') }}
        onChat={id => { showPane(); setSession(id) }} onApp={id => { showPane(); openApp(id) }} onModelSettings={openModelSettings} />
    </Animated.View>
    <Animated.View style={{ flex: 1, backgroundColor: '#fff', borderTopLeftRadius: navigationVisible ? 24 : 0, borderBottomLeftRadius: navigationVisible ? 24 : 0,
      shadowColor: '#000', shadowOpacity: navigationVisible ? .09 : 0, shadowRadius: 24, shadowOffset: { width: -8, height: 0 }, elevation: navigationVisible ? 12 : 0,
      transform: [{ translateX: Animated.multiply(navigationMotion, sidebarWidth) }] }}>
    <View style={{ flex: 1, borderTopLeftRadius: navigationVisible ? 24 : 0, borderBottomLeftRadius: navigationVisible ? 24 : 0, overflow: 'hidden' }}>
    <View collapsable={false} style={styles.pages} accessibilityElementsHidden={navigationVisible} importantForAccessibility={navigationVisible ? 'no-hide-descendants' : 'auto'}>
    <Animated.View style={{ flex: 1, flexDirection: 'row', width: width * 2, transform: [{ translateX: Animated.multiply(pagePosition, -width) }] }}>
      <View style={{ width, flexShrink: 0 }} pointerEvents={tab === 'chat' ? 'auto' : 'none'} accessibilityElementsHidden={tab !== 'chat'} importantForAccessibility={tab === 'chat' ? 'auto' : 'no-hide-descendants'}><View style={{ flex: 1, display: page === 'chat' ? 'flex' : 'none' }}><Chat reveal={reveal} revealTaken={revealTaken} headerStart={<Bell />} onNewcomer={greet} browserEvents={browserEvents} onOpenApp={openApp} onShow={showRequest} onGoals={topic => showPane({ board: 'goals', topic })} onTasks={showTasks} onNote={showMemory} outgoing={outgoing} outgoingTaken={() => setOutgoing(undefined)} api={api} cache={transcriptCache} id={session ?? ''} active={tab === 'chat' && !appId && !appMarketOpen && !board && !navigationVisible && !memoryOpen} bottomInset={bottomInset} openPlugins={openPlugins}
        preparation={preparation} retryPreparation={() => void prepare()} resolving={session === undefined} lookupError={lookupError} retryLookup={() => setLookupAttempt(value => value + 1)}
        selectSession={setSession} onUnavailable={unavailable} openModelSettings={openModelSettings} openConnections={openConnections} /></View>
        {board && <BoardScreen key={board} api={api} page={board} active={tab === 'chat' && !navigationVisible} topInset={inset.top} bottomInset={bottomInset} ask={(text, send, topic) => ask(text, send, topicChat(topic))} topic={goalsTopic} onTopic={setGoalsTopic} />}
        {appMarketOpen && <AppMarket active={tab === 'chat' && !navigationVisible} bottomInset={bottomInset} onExit={() => setAppMarketOpen(false)} />}
        {appsOpen && !appId && !appMarketOpen && <Apps active={tab === 'chat' && !navigationVisible} bottomInset={bottomInset}
          onExit={closeApps} onOpen={openApp} onMarket={() => setAppMarketOpen(true)} onAsk={(text, topic) => ask(text, false, topicChat(topic))} />}
        <OpenApps active={tab === 'chat' && !navigationVisible} selectedId={appId} bottomInset={Math.max(inset.bottom, 8)} onExit={closeApp} onChange={requestAppChange} />
      </View>
      <View style={{ width, flexShrink: 0 }} pointerEvents={tab === 'me' ? 'auto' : 'none'} accessibilityElementsHidden={tab !== 'me'} importantForAccessibility={tab === 'me' ? 'auto' : 'no-hide-descendants'}><Me agentsFocus={agentsFocus} meetKami={() => setMeeting(true)} showMemory={() => showMemory()} api={api} cache={transcriptCache} active={tab === 'me'} page={mePage} onPageChange={setMePage} topic={tasksTopic} onTopic={setTasksTopic}
        section={section} open={next => { setAgentsFocus(undefined); setSection(next) }} close={() => setSection(null)} signOut={signOut} onStopped={onStopped} bottomInset={bottomInset} leaveGuard={leaveGuard} backToChat={() => activate('chat')}
        openChat={id => { showPane(); setSession(id); activate('chat'); setReturnToChat(false) }} returnToChat={returnToChat ? () => { activate('chat'); setReturnToChat(false) } : undefined} /></View>
    </Animated.View>
    </View>
    {!keyboard && !appOnScreen && <View accessibilityRole="tablist" accessibilityElementsHidden={navigationVisible} importantForAccessibility={navigationVisible ? 'no-hide-descendants' : 'auto'} style={[styles.navDock, { bottom: Math.max(inset.bottom, 12), width: barWidth }]}>
      {selectedIndex >= 0 && <Animated.View pointerEvents="none" style={[styles.pill, { width: itemWidth, transform: [{ translateX: Animated.multiply(pillPosition, itemWidth) }] }]} />}
      {tabs.map(({ id, label, Icon }) => <Pressable accessibilityRole="tab" accessibilityLabel={t(label)} accessibilityState={{ selected: selected === id }} key={id}
        onPress={() => choosePage(id)} style={({ pressed }) => [styles.tab, pressed && s.pressed]}>
        <Icon size={21} color={selected === id ? ink : muted} strokeWidth={1.9} />
        <Text numberOfLines={1} maxFontSizeMultiplier={1.15} style={[styles.tabLabel, selected === id && { color: ink }]}>{t(label)}</Text>
      </Pressable>)}
    </View>}
    {navigationVisible && <View style={StyleSheet.absoluteFill}>
      <Animated.View pointerEvents="none" style={[StyleSheet.absoluteFill, { backgroundColor: '#fff', opacity: navigationMotion.interpolate({ inputRange: [0, 1], outputRange: [0, .62] }) }]} />
      <Pressable accessibilityRole="button" accessibilityLabel={t('收起会话列表')} onPress={() => closeNavigation()} style={StyleSheet.absoluteFill} />
    </View>}
    {tab === 'chat' && !appId && <View style={{ position: 'absolute', left: 16, top: inset.top + 10 }}>
      <WorkspaceMenuButton unread={anyUnread} expanded={navigationOpen} onPress={() => navigationOpen ? closeNavigation() : openNavigation()} />
    </View>}
    </View>
    </Animated.View>
  </KeyboardAvoidingView><AppMediaViewer media={appCache.media as MobileAppMedia} /></BellContext.Provider></AgentsContext.Provider></PlacesContext.Provider></TopicsContext.Provider></AppCacheContext.Provider></WorkspaceGestureBlockContext.Provider>
}

const styles = StyleSheet.create({
  app: { flex: 1 },
  pages: { flex: 1, overflow: 'hidden' },
  connect: { flexGrow: 1, paddingHorizontal: 20, width: '100%', maxWidth: 480, alignSelf: 'center' },
  // Kami stands on the top edge of the card.
  greeter: { alignSelf: 'center', marginBottom: -24, zIndex: 1 },
  connectCard: { gap: 16, paddingHorizontal: 22, paddingTop: 30, paddingBottom: 12, borderRadius: 28, borderWidth: 0, backgroundColor: '#fff' },
  manualForm: { gap: 16 },
  connectHeading: { color: ink, fontSize: 26, lineHeight: 33, fontWeight: '700', letterSpacing: -0.4, textAlign: 'center' },
  server: { flexDirection: 'row', flexWrap: 'wrap', alignItems: 'center', justifyContent: 'center', columnGap: 8, rowGap: 4, minHeight: 32 },
  serverName: { flexShrink: 1, color: ink, fontSize: 14, fontWeight: '600' },
  serverChange: { color: muted, fontSize: 14, textDecorationLine: 'underline' },
  languageButton: { flexDirection: 'row', alignSelf: 'flex-end', alignItems: 'center', gap: 6, minHeight: 44, paddingHorizontal: 4 },
  reveal: { position: 'absolute', right: 4, bottom: 2, width: 46, height: 46, alignItems: 'center', justifyContent: 'center' },
  navDock: { position: 'absolute', alignSelf: 'center', flexDirection: 'row', backgroundColor: 'rgba(255,255,255,0.96)', borderRadius: 32, padding: 5,
    boxShadow: '0 4px 22px rgba(23,25,28,0.07)', borderWidth: StyleSheet.hairlineWidth, borderColor: '#eceef0' },
  tab: { flex: 1, height: 50, borderRadius: 25, alignItems: 'center', justifyContent: 'center', gap: 2 },
  tabLabel: { color: muted, fontSize: 11, lineHeight: 14, fontWeight: '600' },
  pill: { position: 'absolute', left: 5, top: 5, bottom: 5, borderRadius: 23, backgroundColor: '#f0f1f2' },
})
