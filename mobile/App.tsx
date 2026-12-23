import { TeamEventCache } from '../frontend/src/team/events'
import { TeamCreation } from './src/TeamCreation'
import { Teams } from './src/Teams'
import { BrowserEvents } from '../frontend/src/browser/store'
import { MobileSpaceMedia, SpaceMediaViewer } from './src/spaceMedia'
import { Introduction, introduced } from './src/Introduction'
import { ChiefProvider, ChiefBit } from './src/Bit'
import { SpaceCache } from '../frontend/src/spaces/cache'
import { SpaceCacheContext } from '../frontend/src/spaces/cacheContext'
import { mobileSpaceStorage } from './src/spaceStorage'
import { languages, LocaleProvider, useLocale } from './src/locale'
import { useCallback, useEffect, useRef, useState } from 'react'
import { AppState, Animated, Easing, Keyboard, KeyboardAvoidingView, Platform, Pressable, ScrollView, StyleSheet, Text, View, useWindowDimensions, BackHandler } from 'react-native'
import { StatusBar } from 'expo-status-bar'
import { File, Paths } from 'expo-file-system'
import { SafeAreaProvider, useSafeAreaInsets } from 'react-native-safe-area-context'
import { Bot, Goal as GoalIcon, Languages, Lightbulb, Link2, MessageCircle, Newspaper } from 'lucide-react-native'
import { Controller, ApiError, problem, normalizeProfile, type Profile } from './src/api'
import { Chat, type Outgoing } from './src/Chat'
import { BoardScreen } from './src/board/Board'
import { BotsScreen } from './src/board/Bots'
import { boardApi, type BoardPage } from '../frontend/src/board/board'
import { splitReplies } from '../frontend/src/chat/replies'
import { dark } from './src/theme'
import { SpaceMarket } from './src/SpaceMarket'
import { Spaces } from './src/Spaces'
import { WorkspaceSidebar } from './src/WorkspaceSidebar'
import { WorkspaceMenuButton } from './src/WorkspaceMenuButton'
import { useWorkspaceDrawer } from './src/useWorkspaceDrawer'
import { WorkspaceGestureBlockContext } from './src/WorkspaceGestures'
import { LanguageSheet } from './src/LanguageSheet'
import { Me, type LeaveGuard, type MePage, type Section } from './src/Me'
import { TranscriptCache } from '../frontend/src/chat/transcriptCache'
import { HostConnection } from '../frontend/src/chat/hostConnection'
import { messageText } from '../frontend/src/chat/transcript'
import { loadMessagePage, teamPath, type TeamEvent, type TeamView } from '../frontend/src/team/types'
import { BackgroundWork } from './src/backgroundWork'
import { trackBackgroundWork, turnNotifier } from './src/turnNotifier'
import { accent, SheetVisibilityContext, Ambient, Button, edge, Field, Hint, ink, muted, Panel, s, useReducedMotion } from './src/ui'

const profileFile = new File(Paths.document, 'controller-profile.json')

function saveProfile(profile: Profile, autoConnect: boolean) {
  try {
    if (!profileFile.exists) profileFile.create()
    profileFile.write(JSON.stringify({ ...profile, autoConnect }))
  } catch {}
}


function connectionError(error: unknown) {
  if (error instanceof ApiError && error.code === 'legacy_account_settings') return problem(error)
  const message = error instanceof Error ? error.message : ''
  return /[\u4e00-\u9fff]/.test(message) ? message : '无法连接。请确认地址、账号和网络，并检查 Controller 是否已启动。'
}

const tabs = [
  { id: 'chat', label: '聊天', Icon: MessageCircle }, { id: 'feed', label: 'Feed', Icon: Newspaper }, { id: 'ideas', label: 'Ideas', Icon: Lightbulb },
  { id: 'goals', label: 'Goals', Icon: GoalIcon }, { id: 'bots', label: 'Bots', Icon: Bot },
] as const
type Tab = 'chat' | 'me'
type BoardTab = BoardPage | 'bots'
type Pane = { space?: string; market?: boolean; team?: string; conversation?: string; board?: BoardTab }

export default function App() {
  return <SafeAreaProvider><StatusBar style={dark ? 'light' : 'dark'} /><LocaleProvider><ChiefProvider><Main /></ChiefProvider></LocaleProvider></SafeAreaProvider>
}

function Main() {
  const { language, t } = useLocale()
  const inset = useSafeAreaInsets()
  const [fields, setFields] = useState<Profile>({ server: '', account: '' })
  const [api, setApi] = useState<Controller>()
  const [busy, setBusy] = useState(false)
  const [restoring, setRestoring] = useState(true)
  const [error, setError] = useState('')
  const [languageOpen, setLanguageOpen] = useState(false)

  useEffect(() => {
    let active = true
    async function restore() {
      try {
        if (!profileFile.exists) return
        const saved = JSON.parse(await profileFile.text())
        const profile = normalizeProfile(saved)
        if (!active) return
        setFields(profile)
        if (saved.autoConnect === false) return
        const controller = new Controller(profile)
        try {
          await controller.connect(false, language)
          if (active) {
            setLanguageOpen(false)
            setApi(controller)
          }
        } catch (error) {
          if (active) setError(connectionError(error))
        }
      } catch {} finally {
        if (active) setRestoring(false)
      }
    }
    void restore()
    return () => { active = false }
  }, [])
  async function connect(create = false) {
    setError('')
    setBusy(true)
    try {
      const profile = normalizeProfile(fields)
      const controller = new Controller(profile)
      await controller.connect(create, language)
      saveProfile(profile, true)
      setFields(profile)
      setLanguageOpen(false)
      setApi(controller)
    } catch (e) {
      setError(connectionError(e))
    } finally { setBusy(false) }
  }

  return <View style={[styles.app, !api && { paddingTop: inset.top }]}>
    <Ambient />
    {api ? <Workspace key={api.profile.server + '/' + api.profile.account} api={api} exitAccount={() => { saveProfile(api.profile, false); turnNotifier?.stopWatching?.(); setApi(undefined) }} /> : <KeyboardAvoidingView style={styles.app} behavior="padding">
      <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={[styles.connect, { paddingBottom: Math.max(inset.bottom, 20) }]}>
        <View style={styles.brand}><ChiefBit size={44} /><Text style={styles.wordmark}>Kami</Text></View>
        <Panel style={{ gap: 17, borderColor: '#d1d4d8' }}>
          <View style={styles.connectHeader}>
            <Text accessibilityRole="header" style={styles.connectHeading}>{t('连接服务器')}</Text>
            <Pressable accessibilityRole="button" accessibilityLabel={t('语言')} accessibilityState={{ expanded: languageOpen }}
              style={({ pressed }) => [styles.languageButton, pressed && s.pressed]} onPress={() => { Keyboard.dismiss(); setLanguageOpen(true) }}>
              <Languages size={16} color={muted} />
              <Text style={s.caption}>{languages.find(item => item.id === language)?.name}</Text>
            </Pressable>
          </View>
          <Field label={t('服务器地址')} keyboardType="url" autoCorrect={false} autoComplete="url" editable={!restoring && !busy} value={fields.server}
            placeholder="https://harness.example.com" onChangeText={server => setFields(old => ({ ...old, server }))} />
          <Field label={t('账号')} autoComplete="username" autoCorrect={false} editable={!restoring && !busy} value={fields.account}
            placeholder={t('输入已有账号')} onChangeText={account => setFields(old => ({ ...old, account }))} />
          <Button label={busy || restoring && fields.server ? t('正在连接…') : t('连接')} primary onPress={() => connect()} busy={busy || (restoring && !!fields.server)} disabled={restoring || !fields.server.trim() || !fields.account.trim()}><Link2 color="white" size={18} /></Button>
          <Pressable accessibilityRole="button" onPress={() => connect(true)} disabled={restoring || busy || !fields.server.trim() || !fields.account.trim()}
            style={{ alignSelf: 'center', paddingVertical: 10, paddingHorizontal: 12 }}>
            <Text style={s.caption}>{t('创建账号并连接')}</Text>
          </Pressable>
          <Hint error>{t(error)}</Hint>
        </Panel>
      </ScrollView>
      {languageOpen && <LanguageSheet onClose={() => setLanguageOpen(false)} />}
    </KeyboardAvoidingView>}
  </View>
}

function Workspace({ api, exitAccount }: { api: Controller; exitAccount: () => void }) {
  const [spaceCache] = useState(() => new SpaceCache((path, options) => api.request(path, options), mobileSpaceStorage(api.profile.server + '/' + api.profile.account), new MobileSpaceMedia(api)))
  const [browserEvents] = useState(() => new BrowserEvents(input => api.request('/v1/host/plugins/streams/request', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) })))
  const [transcriptCache] = useState(() => new TranscriptCache((id, sid, seq, replay, time) => { void spaceCache.shown(id, sid, seq, replay, time).catch(() => {}) }))
  const { t } = useLocale()
  if (spaceCache.media) spaceCache.media.translate = t
  const inset = useSafeAreaInsets()
  const { width, height } = useWindowDimensions()
  const reduced = useReducedMotion()
  const [tab, setTab] = useState<Tab>('chat')
  const [spaceId, setSpaceId] = useState<string>()
  useEffect(() => spaceCache.subscribe('@spaces', () => setSpaceId(current => current && spaceCache.isDeleted(current) ? undefined : current)), [spaceCache])
  const [spaceMarketOpen, setSpaceMarketOpen] = useState(false)
  const [teamsOpen, setTeamsOpen] = useState(false)
  const [teamAction,setTeamAction]=useState<'create'|'definitions'>()
  const [teamSelection,setTeamSelection]=useState<{id:string;conversationId?:string}>({id:''})
  const [board, setBoard] = useState<BoardTab>()
  const [meeting, setMeeting] = useState(false)
  const greet = useCallback(() => { if (!introduced()) setMeeting(true) }, [])
  const [outgoing, setOutgoing] = useState<Outgoing>()
  const selectedTeamId=teamSelection.id
  const selectTeam=useCallback((id:string)=>{setTeamSelection({id});if(!id)setTeamsOpen(false)},[])
  // The chat pane shows one page at a time; with nothing chosen it is the chat.
  const showPane = useCallback((pane: Pane = {}) => {
    setSpaceId(pane.space); setSpaceMarketOpen(!!pane.market); setBoard(pane.board); setTeamsOpen(!!pane.team)
    if (pane.team) setTeamSelection({ id: pane.team, conversationId: pane.conversation })
  }, [])
  const [teamsVisited,setTeamsVisited]=useState(false)
  useEffect(()=>{if(teamsOpen)setTeamsVisited(true)},[teamsOpen])
  const [teamEvents] = useState(() => new TeamEventCache())
  const compactSpace = !!spaceId && tab === 'chat' && width > height
  const [gestureBlocks, setGestureBlocks] = useState(0)
  const blockWorkspaceGestures = useCallback((change: number) => setGestureBlocks(value => Math.max(0, value + change)), [])
  const sidebarWidth = Math.max(250, Math.min(width * .8, 370))
  const { visible: navigationVisible, isOpen: navigationOpen, motion: navigationMotion, open: openNavigation, close: closeNavigation, panHandlers } = useWorkspaceDrawer(sidebarWidth, tab === 'chat' && gestureBlocks === 0, reduced, !spaceId)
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
  const [section, setSection] = useState<Section | null>(null)
  const [session, setSession] = useState<string | undefined>(api.mainSessionId)
  const [lookupError, setLookupError] = useState(false)
  const [lookupAttempt, setLookupAttempt] = useState(0)
  const pagePosition = useRef(new Animated.Value(0)).current
  const barWidth = Math.min(width - 32, 400)
  const itemWidth = (barWidth - 12) / tabs.length
  const selected = tab === 'me' || spaceId || spaceMarketOpen ? undefined : teamsOpen ? 'bots' : board ?? 'chat'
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

  useEffect(() => {
    const connection: HostConnection = new HostConnection(transcriptCache, (cursors, signal, opened, receive, traffic) =>
      api.hostStream(cursors, signal, opened, receive, traffic), event => browserEvents.receive(event), event => { teamEvents.receive(event); work.team(event as TeamEvent) })
    const work: BackgroundWork = new BackgroundWork({
      notifier: turnNotifier, chats: transcriptCache, connection,
      text: { working: t('生成中') + '…', ready: t('Reply ready'), waiting: t('助手需要你的确认') },
      loadTeam: id => api.request<TeamView>(teamPath(id)),
      chatReply: id => {
        const last = transcriptCache.get(id)?.transcript.messages.findLast(message => message.role === 'assistant')
        return last ? splitReplies(messageText(last)).text.trim().slice(0, 500) : ''
      },
      teamReply: async (teamId, conversationId, botId) => {
        const page = await loadMessagePage((path, options) => api.request(path, options), teamPath(teamId) + '/conversations/' + encodeURIComponent(conversationId) + '/messages', [])
        const last = page.messages.findLast(message => message.sender.id === botId)
        return last?.content.map(part => part.text ?? '').join(' ').trim().slice(0, 500) ?? ''
      },
    })
    trackBackgroundWork(work)
    // Only messages that arrive after this point need an Android notification.
    const caughtUp = () => { void boardApi((path, options) => api.request(path, options)).latestNotice().then(({ latest }) => turnNotifier?.noticed?.(latest)).catch(() => {}) }
    turnNotifier?.watch?.(api.profile.server, api.profile.account)
    caughtUp()
    function openFromNotification() {
      const [kind, id] = turnNotifier?.takeOpened()?.split(':') ?? []
      if (!id) return
      const show = () => { setSection(null); setTab('chat'); showPane(kind === 'team' ? { team: id } : {}); if (kind !== 'team') setSession(id) }
      if (leaveGuard.current) leaveGuard.current(show)
      else show()
    }
    if (AppState.currentState !== 'background') connection.start()
    openFromNotification()
    const listener = AppState.addEventListener('change', state => {
      if (state === 'background') { work.leave(); caughtUp() }
      else if (state === 'active') { work.enter(); caughtUp(); openFromNotification() }
    })
    return () => { listener.remove(); trackBackgroundWork(); work.dispose() }
  }, [api, transcriptCache, teamEvents, browserEvents, t, showPane])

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
    const change = () => showPane(id === 'chat' ? {} : { board: id })
    setReturnToChat(false)
    if (tab === 'chat') { Keyboard.dismiss(); change(); return }
    if (leaveGuard.current) leaveGuard.current(() => { setSection(null); setTab('chat'); change() })
    else { setSection(null); setTab('chat'); change() }
  }
  function ask(text: string, send = false) {
    setSession(api.mainSessionId)
    setOutgoing({ session: api.mainSessionId, text, send })
    showPane()
  }
  function openModelSettings() { activate('me'); setMePage('settings'); setSection('models'); setReturnToChat(true) }
  function openPlugins() { activate('me'); setMePage('plugins'); setReturnToChat(true) }
  const bottomInset = keyboard ? Platform.OS === 'ios' ? Math.max(inset.bottom, 8) : 8 : Math.max(inset.bottom, 12) + 76

  return <WorkspaceGestureBlockContext.Provider value={blockWorkspaceGestures}><SpaceCacheContext.Provider value={spaceCache}>{meeting && <Introduction close={prompt => { setMeeting(false); if (prompt) { activate('chat'); ask(prompt) } }} />}{teamAction&&<TeamCreation action={teamAction} api={api} topInset={inset.top} selectedTeamId={selectedTeamId} onClose={()=>setTeamAction(undefined)} onOpenTeam={id=>{setTeamAction(undefined);showPane({team:id})}}/>}<KeyboardAvoidingView {...panHandlers} style={[styles.app, { overflow: 'hidden', backgroundColor: '#fafafa' }]} behavior="padding">
    <Animated.View collapsable={false} pointerEvents={navigationOpen ? 'auto' : 'none'} accessibilityElementsHidden={!navigationVisible} importantForAccessibility={navigationVisible ? 'auto' : 'no-hide-descendants'} style={{ position: 'absolute', top: 0, bottom: 0, left: 0, width: sidebarWidth, opacity: navigationMotion, transform: [{ translateX: navigationMotion.interpolate({ inputRange: [0, 1], outputRange: [-16, 0] }) }] }}>
      <WorkspaceSidebar api={api} cache={transcriptCache} active={navigationOpen} selectedChat={session} selectedSpace={spaceId} selectedMarket={spaceMarketOpen} selectedTeams={teamsOpen} selectedTeam={teamsOpen ? selectedTeamId : undefined} watchTeams={teamEvents.watch} topInset={inset.top} bottomInset={inset.bottom}
        close={closeNavigation} onAddTeam={setTeamAction} onTeams={team => showPane({ team })} onMarket={() => showPane({ market: true })} onLibrary={() => showPane({ board: 'library' })} onSettings={() => { setMePage('settings'); setReturnToChat(true); activate('me') }}
        onChat={id => { showPane(); setSession(id) }} onSpace={id => { showPane({ space: id }); void spaceCache.refresh(id).catch(() => {}) }} onModelSettings={openModelSettings} />
    </Animated.View>
    <Animated.View style={{ flex: 1, backgroundColor: '#fff', borderTopLeftRadius: navigationVisible ? 24 : 0, borderBottomLeftRadius: navigationVisible ? 24 : 0,
      shadowColor: '#000', shadowOpacity: navigationVisible ? .09 : 0, shadowRadius: 24, shadowOffset: { width: -8, height: 0 }, elevation: navigationVisible ? 12 : 0,
      transform: [{ translateX: Animated.multiply(navigationMotion, sidebarWidth) }] }}>
    <View style={{ flex: 1, borderTopLeftRadius: navigationVisible ? 24 : 0, borderBottomLeftRadius: navigationVisible ? 24 : 0, overflow: 'hidden' }}>
    <View collapsable={false} style={styles.pages} accessibilityElementsHidden={navigationVisible} importantForAccessibility={navigationVisible ? 'no-hide-descendants' : 'auto'}>
    <Animated.View style={{ flex: 1, flexDirection: 'row', width: width * 2, transform: [{ translateX: Animated.multiply(pagePosition, -width) }] }}>
      <View style={{ width, flexShrink: 0 }} pointerEvents={tab === 'chat' ? 'auto' : 'none'} accessibilityElementsHidden={tab !== 'chat'} importantForAccessibility={tab === 'chat' ? 'auto' : 'no-hide-descendants'}><View style={{ flex: 1, display: spaceId || spaceMarketOpen || teamsOpen || board ? 'none' : 'flex' }}><Chat onNewcomer={greet} browserEvents={browserEvents} onOpenSpace={setSpaceId} outgoing={outgoing} outgoingTaken={() => setOutgoing(undefined)} api={api} cache={transcriptCache} id={session ?? ''} active={tab === 'chat' && !spaceId && !spaceMarketOpen && !teamsOpen && !board && !navigationVisible} bottomInset={bottomInset} openPlugins={openPlugins}
        preparation={preparation} retryPreparation={() => void prepare()} resolving={session === undefined} lookupError={lookupError} retryLookup={() => setLookupAttempt(value => value + 1)}
        selectSession={setSession} onUnavailable={unavailable} openModelSettings={openModelSettings} /></View>
        {(teamsOpen||teamsVisited)&&<View style={{flex:1,display:teamsOpen?'flex':'none'}} pointerEvents={teamsOpen?'auto':'none'} accessibilityElementsHidden={!teamsOpen} importantForAccessibility={teamsOpen?'auto':'no-hide-descendants'}><SheetVisibilityContext.Provider value={teamsOpen&&tab==='chat'&&!navigationVisible}><Teams selection={teamSelection} onSelectTeam={selectTeam} api={api} watch={teamEvents.watch} topInset={inset.top} active={teamsOpen && tab === 'chat' && !navigationVisible} bottomInset={bottomInset} onExit={() => showPane({ board: 'bots' })} /></SheetVisibilityContext.Provider></View>}
        {board === 'bots' && <BotsScreen api={api} active={tab === 'chat' && !navigationVisible} watch={teamEvents.watch} topInset={inset.top} bottomInset={bottomInset} add={setTeamAction} open={(team, conversation) => showPane({ team, conversation })} />}
        {board && board !== 'bots' && <BoardScreen key={board} api={api} page={board} active={tab === 'chat' && !navigationVisible} topInset={inset.top} bottomInset={bottomInset} ask={ask} />}
        {spaceMarketOpen && <SpaceMarket active={tab === 'chat' && !navigationVisible} bottomInset={bottomInset} onExit={() => setSpaceMarketOpen(false)} />}
        {spaceId && <Spaces api={api} active={tab === 'chat'} selectedId={spaceId} sidebar bottomInset={compactSpace ? Math.max(inset.bottom, 8) : bottomInset}
          onExit={() => setSpaceId(undefined)} />}
      </View>
      <View style={{ width, flexShrink: 0 }} pointerEvents={tab === 'me' ? 'auto' : 'none'} accessibilityElementsHidden={tab !== 'me'} importantForAccessibility={tab === 'me' ? 'auto' : 'no-hide-descendants'}><Me meetKami={() => setMeeting(true)} api={api} cache={transcriptCache} active={tab === 'me'} page={mePage} onPageChange={setMePage}
        section={section} open={setSection} close={() => setSection(null)} exitAccount={exitAccount} bottomInset={bottomInset} leaveGuard={leaveGuard} backToChat={() => activate('chat')}
        openChat={id => { showPane(); setSession(id); activate('chat'); setReturnToChat(false) }} returnToChat={returnToChat ? () => { activate('chat'); setReturnToChat(false) } : undefined} /></View>
    </Animated.View>
    </View>
    {!keyboard && !compactSpace && <View accessibilityRole="tablist" accessibilityElementsHidden={navigationVisible} importantForAccessibility={navigationVisible ? 'no-hide-descendants' : 'auto'} style={[styles.navDock, { bottom: Math.max(inset.bottom, 12), width: barWidth }]}>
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
    {tab === 'chat' && <View style={{ position: 'absolute', left: 16, top: inset.top + (compactSpace ? 2 : 10) }}>
      <WorkspaceMenuButton expanded={navigationOpen} onPress={() => navigationOpen ? closeNavigation() : openNavigation()} />
    </View>}
    </View>
    </Animated.View>
  </KeyboardAvoidingView><SpaceMediaViewer media={spaceCache.media as MobileSpaceMedia} /></SpaceCacheContext.Provider></WorkspaceGestureBlockContext.Provider>
}

const styles = StyleSheet.create({
  app: { flex: 1 },
  pages: { flex: 1, overflow: 'hidden' },
  connect: { flexGrow: 1, justifyContent: 'center', paddingHorizontal: 23, width: '100%', maxWidth: 480, alignSelf: 'center', gap: 21 },
  connectHeader: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'space-between', alignItems: 'center', columnGap: 8 },
  connectHeading: { color: ink, fontSize: 23, lineHeight: 30, fontWeight: '600', letterSpacing: -0.3 },
  languageButton: { flexDirection: 'row', alignItems: 'center', gap: 6, minHeight: 44, paddingHorizontal: 4 },
  brand: { alignItems: 'center', gap: 6 },
  connectLogo: { width: 104, height: 104 },
  wordmark: { color: ink, fontSize: 24, fontWeight: '600', letterSpacing: -0.5 },
  navDock: { position: 'absolute', alignSelf: 'center', flexDirection: 'row', backgroundColor: 'rgba(255,255,255,0.96)', borderRadius: 32, padding: 5,
    boxShadow: '0 4px 22px rgba(23,25,28,0.07)', borderWidth: StyleSheet.hairlineWidth, borderColor: '#eceef0' },
  tab: { flex: 1, height: 50, borderRadius: 25, alignItems: 'center', justifyContent: 'center', gap: 2 },
  tabLabel: { color: muted, fontSize: 11, lineHeight: 14, fontWeight: '600' },
  pill: { position: 'absolute', left: 5, top: 5, bottom: 5, borderRadius: 23, backgroundColor: '#f0f1f2' },
})
