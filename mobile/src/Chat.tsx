import { ChatComposer, DraftAttachments, AttachmentToolbarSheet, composerStyles } from './ChatComposer'
import { MentionList, useMentions } from './MentionList'
import { ChatEnd, nearEnd } from './topics/chatEnd'
import { DraftTags } from './topics/DraftTags'
import { TopicSheet } from './topics/TopicMenu'
import { useReading } from './topics/useReading'
import { useTopics } from '../../frontend/src/topics/useTopics'
import { PinnedApps, pinnedHeight } from './PinnedApps'
import { useKnownApps, usePinnedApps } from '../../frontend/src/apps/placesContext'
import { chatThreadStyle } from './chatAppearance'
import { useTransientFeedback } from '../../frontend/src/chat/useTransientFeedback'
import { BrowserCard } from './BrowserCard'
import { browserAnchor, useBrowserCards } from '../../frontend/src/browser/useBrowserCards'
import type { BrowserEvents } from '../../frontend/src/browser/store'
import { ChiefBit, useChief } from './Bit'
import { greetedBy } from '../../frontend/src/chat/welcome'
import type { BotState } from '../../frontend/src/bots/bits'
import { stateNames } from '../../frontend/src/bots/looks'
import { useChiefState } from '../../frontend/src/bots/useChiefState'
import { VideoViewport, notifyVideoViewport } from './VideoViewport'
import { useLocale } from './locale'
import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentRef, type ComponentType, type ReactElement, type ReactNode } from 'react'
import { ActivityIndicator, Animated, AppState, Easing, Keyboard, Platform, Pressable, ScrollView, StyleSheet, Text, useWindowDimensions, View, type ViewProps } from 'react-native'
import { ArrowUp, ChevronDown, Hash, MessageCircleQuestion, Mic, Phone, Plus, ShieldAlert, Square, X } from 'lucide-react-native'
import type { AppRow } from '../../frontend/src/apps/bridge'
import { attemptMessage, emptyTranscript, groupAssistantReplies, messageResults, messageText, textMessage, visibleQueue, type Message } from '../../frontend/src/chat/transcript'
import type { TranscriptCache } from '../../frontend/src/chat/transcriptCache'
import { ApiError, Controller, problem, type ModelSelection, type ModelSettings } from './api'
import { activeEffort, effortNames } from '../../frontend/src/settings/effort'
import { LibrarySheet, ModelSheet, QuestionSheet } from './ChatSheets'
import MaskedView from '@react-native-masked-view/masked-view'
import { LinearGradient } from 'expo-linear-gradient'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { ChatMenu } from './ChatMenu'
import { HostFilesSheet } from './HostFilesSheet'
import { ImageViewer } from './ImageViewer'
import { addAttachments, pickPhotos, readLibrary, type LibraryEntry } from './library'
import { MessageLayout, MessageView, type Preview } from './Message'
import { TypingBubble } from './TypingBubble'
import { currentSign } from '../../frontend/src/chat/sign'
import { useAwaited } from '../../frontend/src/chat/useAwaited'
import { useOpened } from './useOpened'
import { accent, Button, edge, glass, Hint, IconButton, ink, muted, s, Sheet, SheetScroll, useReducedMotion, userBubble, warning, wash } from './ui'
import { ApprovalSheet, PermissionSheet, permissionNames } from './PermissionSheets'
import type { PermissionMode } from '../../frontend/src/chat/permissions'
import { useTranscript } from './useTranscript'
import { MessageActionsSheet, Quote, useScreenReader, type MessageUpdate } from './MessageParts'
import { messagePlaces, offeredReplies, quoteOf, toggleReaction, type MessageLink, type MessageQuote } from '../../frontend/src/chat/marks'
import { VoiceCall } from './VoiceCall'
import { WhyThis } from './memory/WhyThis'
import { useListening } from './voice'
import { joinSpeech } from '../../frontend/src/chat/voiceStream'
import { cardReplies } from '../../frontend/src/chat/cards/replies'
import { CardContext } from '../../frontend/src/chat/cards/useCards'
import { mobileCardCalls } from './cards/calls'
import { WaitingApprovalCards } from './cards/ApprovalCard'
import { DraftCard } from './cards/DraftCard'
import { RequestPlaces, useReveal } from './cards/requests'
import { useChatWork } from '../../frontend/src/agents/useChatWork'
import { SignInCard } from './agents/SignInSteps'
import { TaskCard } from './agents/TaskCard'
import { useStable } from '../../frontend/src/useStable'
import { reconnectNoticeDelay, useDelayed } from '../../frontend/src/useDelayed'
import { Drafts, joinText, MessageIds } from '../../frontend/src/chat/drafts'
import { askForNotifications, trackSend } from './turnNotifier'
import { useTextPlayback } from '../../frontend/src/chat/useTextPlayback'
import type { ChatTimings } from '../../frontend/src/chat/timing'
import { AppChatBar } from './apps/AppHistory'
import { chatTimingStore } from './appStorage'
import { phoneTimings } from './timing'

/** A request, task or message to bring into view, from the bell, a link or a notification. With `seq` it is a message that can be on an older page. */
export type Reveal = { chat: string; id: string; seq?: number }
/** Text another page hands to a chat, as a draft or as a message. */
export type Outgoing = { session: string; text: string; send: boolean }

type Props = {
  reveal?: Reveal; revealTaken: () => void
  /** Stands beside the button of the chat list. */
  headerStart?: ReactNode
  outgoing?: Outgoing; outgoingTaken: () => void
  /** The main chat has nothing in it but the greeting. */
  onNewcomer: () => void
  browserEvents: BrowserEvents
  api: Controller; cache: TranscriptCache; id: string; active: boolean
  preparation: 'running' | 'failed' | ''; retryPreparation: () => void
  resolving: boolean; lookupError: boolean; retryLookup: () => void
  onOpenApp: (id: string) => void
  /** Shows a chat, and there a message, request or task. */
  onShow: (chat: string, id?: string, seq?: number) => void
  /** Shows the goals or tasks of a topic. */
  onGoals: (topic: string) => void; onTasks: (topic: string) => void
  /** Shows a note of the memory. */
  onNote: (path: string) => void
  bottomInset: number; openPlugins: () => void
  selectSession: (id: string) => void; onUnavailable: (id: string) => void; openModelSettings: () => void; openConnections: () => void
}
const HeaderMask = MaskedView as unknown as ComponentType<ViewProps & { maskElement: ReactElement }>
// Unsent text and attachments stay with their chat until the app closes.
const drafts = new Drafts<{ text: string; files: LibraryEntry[]; replyTo?: MessageQuote }>()
const messageIds = new MessageIds()
type Overlay = 'topic' | 'files' | 'model' | 'permission' | 'tools' | 'image' | 'file' | ''

export function Chat({ browserEvents, api, cache, id, active, preparation, retryPreparation, resolving, lookupError, retryLookup, selectSession, onUnavailable, openModelSettings, openConnections, bottomInset, openPlugins, onOpenApp, onShow, onGoals, onTasks, onNote, outgoing, outgoingTaken, onNewcomer, reveal, revealTaken, headerStart }: Props) {
  const { t, language } = useLocale()
  const { called } = useChief()
  const topics = useTopics(), knownApps = useKnownApps(), main = id === api.mainSessionId
  const slug = main || knownApps.some(app => app.chat === id) ? '' : topics.topicOf(id), topic = slug ? topics.topics.find(item => item.slug === slug) : undefined
  const inset = useSafeAreaInsets()
  const headerHeight = inset.top + 80
  const draftKey = api.profile.server + '/' + api.profile.account + '/' + id
  const [draft, setDraft] = useState(() => drafts.get(draftKey)?.text ?? '')
  const [attachments, setAttachments] = useState<LibraryEntry[]>(() => drafts.get(draftKey)?.files ?? [])
  const [replyTo, setReplyTo] = useState(() => drafts.get(draftKey)?.replyTo)
  const draftOwner = useRef(draftKey)
  const [selectedModel, setSelectedModel] = useState<ModelSelection | null>(null)
  const [modelSettings, setModelSettings] = useState<ModelSettings>()
  const defaultModel = modelSettings?.endpoints[modelSettings.defaultEndpointId]?.models[0] ?? ''
  const effort = activeEffort(modelSettings, selectedModel ?? (defaultModel ? { endpointId: modelSettings!.defaultEndpointId, modelId: defaultModel } : undefined))
  const [permission, setPermission] = useState<{ id: string; mode: PermissionMode }>()
  const [overlay, show] = useState<Overlay>('')
  const [sendingTo, setSendingTo] = useState<ReadonlySet<string>>(new Set())
  const sending = sendingTo.has(id)
  const [activity, setActivity] = useState<{ id: string; state: BotState }>({ id: '', state: 'idle' })
  const reportActivity = useCallback((state: BotState) => setActivity(previous => previous.id === id && previous.state === state ? previous : { id, state }), [id])
  const [creating, setCreating] = useState(false)
  const createInFlight = useRef(false)
  const [picking, setPicking] = useState(false)
  const [notice, setNotice] = useTransientFeedback(id)
  const [modelRequired, setModelRequired] = useState<'setup' | 'selection'>()
  const [pending, setPending] = useState<Pending>()
  useEffect(() => {
    if (draftOwner.current !== draftKey) {
      draftOwner.current = draftKey
      setDraft(drafts.get(draftKey)?.text ?? '')
      setAttachments(drafts.get(draftKey)?.files ?? [])
      setReplyTo(drafts.get(draftKey)?.replyTo)
      setNotice('')
      setPending(undefined)
      return
    }
    drafts.keep(draftKey, draft || attachments.length || replyTo ? { text: draft, files: attachments, ...(replyTo && { replyTo }) } : undefined)
  }, [draftKey, draft, attachments, replyTo])
  const timings = useMemo(() => phoneTimings(chatTimingStore, timing => api.logTiming(Platform.OS, timing)), [api])
  const scopedId = useRef(id)
  scopedId.current = id

  useEffect(() => {
    if (!active || !id) return
    let stale = false
    setSelectedModel(null)
    api.modelSettings().then(settings => {
      if (!stale) setModelSettings(settings)
    }).catch(() => {})
    api.sessionPermission(id).then(state => { if (!stale) setPermission({ id, mode: state.mode }) }).catch(() => {})
    api.sessionModel(id).then(model => { if (!stale) setSelectedModel(model.selection) }).catch(() => {})
    return () => { stale = true }
  }, [api, active, id])

  async function choose(model: ModelSelection) {
    if (!id) return
    await api.selectModel(id, model)
    if (scopedId.current === id) { setSelectedModel(model); if (cache.get(id)?.transcript.activeTurn != null) setNotice('将在下一轮使用此模型。') }
  }
  function switchChat(next?: string) {
    Keyboard.dismiss()
    setNotice('')
    setPending(undefined)
    if (next) selectSession(next)
    else onUnavailable(id)
    show('')
  }
  async function createChat() {
    if (createInFlight.current || sending) return
    createInFlight.current = true
    setCreating(true)
    setNotice('')
    try {
      const { sessionId } = await api.createSession()
      topics.added({ sessionId, createdAt: new Date().toISOString() })
      switchChat(sessionId)
    } catch (error) {
      setNotice(problem(error, '无法创建会话，请重试。'))
      if (error instanceof ApiError && error.code === 'model_default_required') { show(''); setModelRequired('setup') }
    } finally {
      createInFlight.current = false
      setCreating(false)
    }
  }
  function add(items: LibraryEntry[]) { setAttachments(addAttachments(attachments, items)) }
  async function photos() {
    setNotice('')
    setPicking(true)
    try { const items = await pickPhotos(); if (scopedId.current === id) add(items) }
    catch (e) { setNotice(e instanceof Error ? e.message : '无法添加图片。') }
    finally { setPicking(false) }
  }
  function isIdle() {
    const transcript = cache.get(id)?.transcript
    return !transcript || transcript.activeTurn === null && !transcript.queue.length
  }
  const livePermission = () => cache.get(id)?.transcript.permission?.mode ?? (permission?.id === id ? permission.mode : undefined)
  /** `tapped` is when the person sent it by hand, if they did. */
  async function deliver(content: string, files: LibraryEntry[] = [], tapped?: number, fromCard = false, replyTo?: MessageQuote) {
    if (!id || sending || (!content && !files.length)) return false
    setSendingTo(old => new Set(old).add(id))
    setNotice('')
    const settle = trackSend(id)
    const messageId = messageIds.next(draftKey, content, files, replyTo?.messageId)
    if (tapped !== undefined) timings.tap(id, messageId, tapped, cache.get(id)?.transcript ?? emptyTranscript(), files.length > 0)
    if (isIdle()) setPending({ id: messageId, session: id, text: content, files, replyTo })
    try {
      const { messageId: accepted } = await api.send(id, content, files, messageId, fromCard, replyTo?.messageId)
      settle(true)
      // An older Host chooses its own IDs.
      if (accepted !== messageId) setPending(current => current?.id === messageId ? { ...current, id: accepted } : current)
      void askForNotifications()
      return true
    } catch (e) {
      if (cache.hasMessage(id, messageId)) { settle(true); return true } // Only the answer was lost.
      settle(false)
      messageIds.failed(draftKey, messageId, content, files, replyTo?.messageId)
      timings.failed(messageId)
      setPending(current => current?.id === messageId ? undefined : current)
      if (scopedId.current !== id) return false
      setNotice(problem(e, '发送失败，输入内容已保留。'))
      if (e instanceof ApiError && ['model_unconfigured', 'model_unavailable', 'model_default_required'].includes(e.code)) setModelRequired(e.code === 'model_unavailable' ? 'selection' : 'setup')
      return false
    } finally { setSendingTo(old => { const next = new Set(old); next.delete(id); return next }) }
  }
  async function send(tapped: number) {
    dictation.cancel()
    // The message leaves the box at once, and returns only if it cannot be sent.
    setDraft('')
    setAttachments([])
    setReplyTo(undefined)
    if (await deliver(draft.trim(), attachments, tapped, false, replyTo)) return
    if (scopedId.current !== id) { drafts.giveBack(draftKey, { text: draft, files: attachments, ...(replyTo && { replyTo }) }); return }
    setDraft(newer => joinText(draft, newer))
    setAttachments(newer => [...attachments, ...newer])
    setReplyTo(newer => replyTo ?? newer)
  }
  const mentions = useMentions(draft, setDraft)
  const pinned = usePinnedApps(id, id === api.mainSessionId)
  const written = Boolean(draft.trim() || attachments.length)
  const [calling, setCalling] = useState(false)
  useEffect(() => setCalling(false), [id])
  const beforeDictation = useRef('')
  const dictation = useListening(language, {
    onText: text => setDraft(joinSpeech(beforeDictation.current, text)),
    onProblem: setNotice, onEnd: () => {},
  }, { api })
  useEffect(() => dictation.cancel, [id])
  useEffect(() => {
    if (!outgoing || outgoing.session !== id) return
    outgoingTaken()
    if (outgoing.send) void deliver(outgoing.text).then(sent => { if (!sent && scopedId.current === id) setDraft(current => current || outgoing.text) })
    else setDraft(current => joinText(current, outgoing.text))
  }, [outgoing, id])

  const preparationNotice = preparation === 'failed' ? <View style={styles.preparation}>
    <Text style={[s.meta, { flex: 1 }]}>{t('部分插件未能准备完成。')}</Text>
    <Pressable accessibilityRole="button" onPress={retryPreparation} style={{ minHeight: 44, justifyContent: 'center' }}><Text style={s.caption}>{t('重试')}</Text></Pressable>
  </View> : null
  return <>
    <View style={{ flex: 1, paddingBottom: bottomInset, backgroundColor: '#fff' }}>
    <View style={{ flex: 1 }}>
    {!id ? <View style={[styles.emptyChat, { paddingTop: headerHeight }]}>
      <ChiefBit accessibilityLabel={called} state="idle" still={!active} size={160} />
      {resolving && !lookupError ? <ActivityIndicator color={accent} accessibilityLabel={t('正在读取会话…')} />
        : <Button label={t('创建新会话')} primary busy={creating} onPress={createChat}><Plus size={18} color="white" /></Button>}
      {resolving && lookupError && <Button label={t('重新加载')} onPress={retryLookup} />}
      {!overlay && !!notice && <View style={styles.createError}><Hint error={notice !== '将在下一轮使用此模型。'}>{t(notice)}</Hint>
        {notice.includes('默认模型') && <Button label={t('打开模型设置')} onPress={openModelSettings} />}
      </View>}
    </View> : <Conversation reveal={reveal?.chat === id ? reveal : undefined} revealTaken={revealTaken} onNewcomer={onNewcomer} browserEvents={browserEvents} onOpenApp={onOpenApp} onShow={onShow} onNote={onNote} key={id} api={api} cache={cache} id={id} topInset={headerHeight} pinned={pinned} lead={preparationNotice} active={active && !overlay} onUnavailable={onUnavailable} timings={timings} openConnections={openConnections} quote={setReplyTo} say={(text, tapped, fromCard, about) => deliver(text, [], tapped, fromCard, about)} calling={calling} endCall={() => setCalling(false)}
      pending={pending?.session === id ? pending : undefined} sending={sending} onActivityChange={reportActivity}
      renderComposer={({ fresh, generation, cancel, questionButton }) => <View style={composerStyles.shell}>
        {questionButton}
        <DraftAttachments items={attachments} remove={id => setAttachments(previous => previous.filter(entry => entry.id !== id))} />
        {id === api.mainSessionId && fresh && <View style={{ flexDirection: 'row', justifyContent: 'center', gap: 24, marginBottom: 10 }}>
          <Pressable onPress={openModelSettings}><Text style={[s.caption, { color: accent }]}>{t('配置模型')}</Text></Pressable>
          <Pressable onPress={openPlugins}><Text style={[s.caption, { color: accent }]}>{t('查看插件')}</Text></Pressable>
        </View>}
        {replyTo && <View style={styles.composerQuote}><Quote quote={replyTo} onRemove={() => setReplyTo(undefined)} /></View>}
        <MentionList mentions={mentions} />
        <DraftTags text={draft} />
        <ChatComposer {...mentions.field} accessibilityLabel={t('消息')} placeholder={t('问点什么，或交给我一项任务…')} value={draft}
          onChangeText={setDraft}>
            <IconButton label={t('工具栏')} disabled={picking || sending} style={composerStyles.toolButton} onPress={() => { Keyboard.dismiss(); show('tools') }}><Plus size={23} color={ink} /></IconButton>
            <View style={{ flex: 1 }} />
            {generation && <IconButton label={t('停止生成')} onPress={cancel} style={composerStyles.toolButton}><Square fill={accent} size={15} color={accent} /></IconButton>}
            {/* The send button takes the place of the microphone when there is something to send. */}
            {(!written && !sending || dictation.listening) && <IconButton label={t(dictation.listening ? 'Stop dictation' : 'Dictate')} accessibilityState={{ selected: dictation.listening }} disabled={sending} style={[composerStyles.toolButton, dictation.listening && { backgroundColor: userBubble }]}
              onPress={() => { if (dictation.listening) dictation.stop(); else { setNotice(''); beforeDictation.current = draft.trim(); void dictation.start() } }}><Mic size={21} color={ink} /></IconButton>}
            {(written || sending) && <IconButton label={t('发送消息')} disabled={sending || !written} style={composerStyles.send} onPress={() => { const tapped = performance.now(); Keyboard.dismiss(); void send(tapped) }}>
              {sending ? <ActivityIndicator color="white" /> : <ArrowUp size={21} color="#fff" strokeWidth={2.6} />}
            </IconButton>}
        </ChatComposer>
        {!!notice && <View><Hint error={notice !== '将在下一轮使用此模型。'}>{t(notice)}</Hint>{notice.includes('默认模型') && <Button label={t('打开模型设置')} onPress={openModelSettings} />}</View>}
      </View>}
    />}
    </View>
    <View pointerEvents="box-none" style={[styles.headerLayer, { height: headerHeight + 16 }]}>
      <View pointerEvents="none" style={StyleSheet.absoluteFill}>
        <HeaderMask style={StyleSheet.absoluteFill} maskElement={<LinearGradient colors={['#000', 'rgba(0,0,0,0.88)', 'rgba(0,0,0,0.48)', 'rgba(0,0,0,0.12)', 'transparent']} locations={[0, .35, .65, .88, 1]} style={StyleSheet.absoluteFill} />}>
          <View style={[StyleSheet.absoluteFill, { backgroundColor: '#fff' }]} />
        </HeaderMask>
      </View>
      <View pointerEvents="box-none" style={[styles.head, { marginTop: inset.top }]}>
        {!!id && <View style={styles.brandPosition} pointerEvents="box-none"><FloatingLogo active={active} main={main} topic={topic?.title} onTopic={() => { Keyboard.dismiss(); show('topic') }} state={activity.id === id ? activity.state : 'idle'} /></View>}
        <View style={{ width: 44, height: 44 }} />
        {headerStart}
        <View pointerEvents="none" style={{ flex: 1 }} />
        {!!id && <IconButton label={t('Talk to {name}', { name: called })} onPress={() => { Keyboard.dismiss(); dictation.cancel(); setCalling(true) }}><Phone size={21} color={ink} strokeWidth={1.75} /></IconButton>}
        <ChatMenu onFiles={() => show('files')} onPlugins={openPlugins} onModel={() => show('model')} onPermission={() => {
          const mode = livePermission()
          if (mode) { setPermission({ id, mode }); show('permission') }
        }} choices={id ? () => ({ model: (selectedModel?.modelId || defaultModel || t('选择模型')) + (effort ? ' · ' + t(effortNames[effort]) : ''),
          permission: livePermission() ? t(permissionNames[livePermission()!]) : '', permissionDisabled: !isIdle() || sending || !livePermission() }) : undefined} />
      </View>
    </View>
    </View>
    {overlay === 'topic' && topic && <TopicSheet api={api} topic={topic} chat={id} close={() => show('')} go={{ chat: onShow, goals: onGoals, tasks: onTasks, app: onOpenApp }} />}
    {overlay === 'permission' && permission?.id === id && <PermissionSheet mode={permission.mode} close={() => show('')}
      choose={async mode => { const state = await api.selectPermission(id, mode); if (scopedId.current === id) setPermission({ id, mode: state.mode }) }} />}
    {modelRequired && <Sheet title={t(modelRequired === 'selection' ? '选择模型' : '配置模型')} onClose={() => setModelRequired(undefined)}>{afterClose => <SheetScroll>
      <Text style={s.body}>{t(modelRequired === 'selection' ? '当前会话的模型不可用，请重新选择。' : '请先配置模型，再开始聊天。')}</Text>
      <Hint>{t('文字和附件已保留在输入框中。')}</Hint>
      {modelRequired === 'selection' && <Button primary label={t('选择模型')} onPress={() => afterClose(() => { setModelRequired(undefined); show('model') })} />}
      <Button primary={modelRequired !== 'selection'} label={t('打开模型设置')} onPress={() => afterClose(() => { setModelRequired(undefined); openModelSettings() })} />
    </SheetScroll>}</Sheet>}
    {overlay === 'files' && <HostFilesSheet api={api} close={() => show('')} />}
    {overlay === 'model' && <ModelSheet api={api} choice={selectedModel} choose={choose} close={() => show('')} settingsOpen={openModelSettings} />}
    {overlay === 'tools' && <AttachmentToolbarSheet close={() => show('')} photos={photos} images={() => {
      try { if (readLibrary('image').length) show('image'); else void photos() }
      catch { setNotice('无法读取本地图片。'); show('') }
    }} files={() => show('file')} />}
    {(overlay === 'image' || overlay === 'file') && <LibrarySheet kind={overlay} close={() => show('')} add={add}
      remove={ids => setAttachments(previous => previous.filter(item => !ids.includes(item.id)))} />}
  </>
}

/** Kami above the chat, in the same look everywhere. In a topic's chats the plate names the topic and opens what belongs to it. */
function FloatingLogo({ active, state, main, topic, onTopic }: { active: boolean; state: BotState; main: boolean; topic?: string; onTopic: () => void }) {
  const { t } = useLocale(), { width } = useWindowDimensions()
  const { called } = useChief()
  const reduced = useReducedMotion()
  const offset = useRef(new Animated.Value(0)).current
  const pulse = useRef(new Animated.Value(1)).current
  const busy = state === 'thinking' || state === 'working'
  useEffect(() => {
    if (!busy || !active || reduced) { pulse.setValue(1); return }
    const animation = Animated.loop(Animated.sequence([
      Animated.timing(pulse, { toValue: .3, duration: 750, easing: Easing.inOut(Easing.sin), useNativeDriver: true }),
      Animated.timing(pulse, { toValue: 1, duration: 750, easing: Easing.inOut(Easing.sin), useNativeDriver: true }),
    ]))
    animation.start()
    return () => animation.stop()
  }, [busy, active, reduced, pulse])
  useEffect(() => {
    if (!active || reduced) { offset.setValue(0); return }
    const settings = { duration: 1450, easing: Easing.inOut(Easing.sin), useNativeDriver: true }
    const animation = Animated.loop(Animated.sequence([
      Animated.timing(offset, { ...settings, toValue: -4 }),
      Animated.timing(offset, { ...settings, toValue: 0 }),
    ]))
    animation.start()
    return () => animation.stop()
  }, [active, offset, reduced])
  const label = state === 'idle' || state === 'done' ? topic ?? called : t(stateNames[state]) + '…'
  const plate = <View style={styles.brandStatus}>
    {busy ? <Animated.View style={[styles.workingDot, { opacity: pulse }]} /> : !!topic && <Hash size={13} color={ink} />}
    <Text numberOfLines={1} style={styles.brandName}>{label}</Text>
  </View>
  return <Animated.View accessible={!topic} pointerEvents={topic ? 'box-none' : 'none'} accessibilityLabel={label === called ? label : called + ' · ' + label} accessibilityLiveRegion="polite" testID={'floating-bit-' + state}
    style={[styles.brandBadge, { transform: [{ translateY: offset }] }]}>
    <View pointerEvents="none" style={styles.brandAvatar}><ChiefBit state={state} shifts={main} still={!active} size={48} /></View>
    {topic ? <Pressable testID="topic-button" accessibilityRole="button" accessibilityLabel={[t('Topic: {name}', { name: topic }), label !== topic && label].filter(Boolean).join(', ')} hitSlop={8} onPress={onTopic}
      // The buttons of the header stand on both sides.
      style={({ pressed }) => [styles.brandNamePlate, { maxWidth: Math.max(96, width - 228) }, pressed && s.pressed]}>{plate}</Pressable> : <View style={styles.brandNamePlate}>{plate}</View>}
  </Animated.View>
}

type Pending = { id: string; session: string; text: string; files: LibraryEntry[]; replyTo?: MessageQuote }
function Conversation({ reveal, revealTaken, timings, onNewcomer, browserEvents, api, cache, id, pending, active, sending, onUnavailable, onActivityChange, renderComposer, topInset, pinned, lead, onOpenApp, onShow, onNote, openConnections, say, quote, calling, endCall }: {
  reveal?: Reveal; revealTaken: () => void
  onNewcomer: () => void
  timings: ChatTimings
  openConnections: () => void
  quote: (message: MessageQuote) => void
  /** `about` is the message that the text answers. */
  say: (text: string, tapped?: number, fromCard?: boolean, about?: MessageQuote) => Promise<boolean>; calling: boolean; endCall: () => void
  browserEvents: BrowserEvents; api: Controller; cache: TranscriptCache; id: string; pending?: Pending; active: boolean; sending: boolean
  onUnavailable: (id: string) => void; topInset: number; pinned: AppRow[]; lead?: React.ReactNode
  onOpenApp: (id: string) => void; onShow: Props['onShow']; onNote: Props['onNote']
  onActivityChange: (state: BotState) => void
  renderComposer: (controls: { fresh: boolean; generation: boolean; cancel: () => void; questionButton?: React.ReactNode }) => React.ReactNode
}) {
  const { t, language } = useLocale()
  const { state, before, older, loadOlder, loading, connecting, error, unavailable, reload } = useTranscript(api, id, cache)
  const reconnecting = useDelayed(connecting && active, reconnectNoticeDelay)
  useEffect(() => { if (unavailable) onUnavailable(id) }, [id, onUnavailable, unavailable])
  const [closedQuestion, hideQuestion] = useState('')
  const [preview, setPreview] = useState<Preview>()
  const [failed, setFailed] = useTransientFeedback(id)
  useEffect(() => cache.subscribeNotices(id, setFailed), [cache, id, setFailed])
  const scroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const panel = useRef<ComponentRef<typeof View>>(null)
  const following = useRef(true)
  const [away, setAway] = useState(false), [readingBack, setReadingBack] = useState(false)
  const end = useRef(new ChatEnd()).current, [atEnd, setAtEnd] = useState(true)
  const lookAtEnd = () => setAtEnd(following.current || end.inView)
  // The keyboard and loading images also move the end of the chat. Only a drag
  // means that the reader wants to stop following it.
  const dragged = useRef(false)
  useEffect(() => { if (pending) { following.current = true; dragged.current = false; setAway(false); setReadingBack(false); scroll.current?.scrollToEnd({ animated: false }) } }, [pending])
  const turn = state.activeTurn
  const question = state.questions[0]
  const unseen = pending && !state.messages.some(message => message.id === pending.id) ? pending : undefined
  const messages = useMemo(() => {
    const messages = state.messages.slice()
    if (unseen && !unseen.files.length) messages.push({ ...textMessage(unseen.id, unseen.text), replyTo: unseen.replyTo })
    const draft = state.draft ? attemptMessage(state.draft) : null
    if (draft) messages.push(draft)
    return messages
  }, [state.messages, state.draft, unseen])
  const reduced = useReducedMotion()
  const [foreground, setForeground] = useState(AppState.currentState === 'active')
  useEffect(() => {
    const listener = AppState.addEventListener('change', state => setForeground(state === 'active'))
    return () => listener.remove()
  }, [])
  const playback = useTextPlayback(api.profile.account + '/' + id, messages,
    active && foreground && !reduced && !loading && !connecting, state.streamEpoch)
  const awaiting = useAwaited(state, unseen?.id, connecting)
  const browserCards = useBrowserCards(browserEvents, active && foreground, browserAnchor(playback.messages.at(-1)), id)
  const { called } = useChief()
  const grouped = groupAssistantReplies(playback.messages)
  const replies = id === api.mainSessionId && before === null ? greetedBy(grouped, called) : grouped
  const { cards, store: browsers, dismiss: dismissBrowser, anchors } = browserCards
  const renderBrowsers = useCallback((after: string | null) => cards.filter(card => card.after === after).map(card => <BrowserCard key={card.key} store={browsers} browserKey={card.key} onClose={() => dismissBrowser(card.key)} />), [cards, browsers, dismissBrowser])
  const work = useChatWork(id, replies, state.toolResults, turn)
  const openApp = useStable(onOpenApp)
  const openLink = useStable((link: MessageLink) => onShow(link.sessionId, link.messageId, link.seq))
  const openUpdate = useStable((update: MessageUpdate) => onShow(id, update.messageId, update.seq))
  const sendReply = useStable((text: string, tapped: number) => say(text, tapped, true))
  const showConnections = useStable(openConnections)
  const cardCalls = useMemo(() => mobileCardCalls(api, cache, id), [api, cache, id])
  const answered = useMemo(() => cardReplies(unseen ? [...state.messages, textMessage(unseen.id, unseen.text)] : state.messages, state.queue, state.toolResults, t, language),
    [state.messages, state.queue, state.toolResults, unseen, t, language])
  const cardsActive = active && foreground
  const cardHost = useMemo(() => ({ calls: cardCalls, replies: answered, active: cardsActive, busy: sending, send: sendReply, openConnections: showConnections }),
    [cardCalls, answered, cardsActive, sending, sendReply, showConnections])
  const idle = turn === null && !state.queue.length
  const generating = turn !== null || playback.pending
  const newcomer = id === api.mainSessionId && active && !loading && !connecting && !error && !unavailable && before === null && state.messages.length <= 1 && idle && !awaiting && !sending
  useEffect(() => { if (newcomer) onNewcomer() }, [newcomer, onNewcomer])
  const chiefState = useChiefState(id, state, awaiting || sending)
  useEffect(() => { onActivityChange(chiefState) }, [chiefState, onActivityChange])
  const queue = visibleQueue(state, unseen ? [...state.messages, textMessage(unseen.id, unseen.text)] : state.messages)
  const places = useMemo(() => messagePlaces(state.messages), [state.messages])
  const offers = offeredReplies(replies, places, state.marks, idle && !generating && !awaiting && !question)
  const screenReader = useScreenReader()
  const [acting, setActing] = useState<{ message: Message; place: string }>()
  const [why, setWhy] = useState<{ turn: number; quote: MessageQuote }>()
  const act = useStable((message: Message, place: string) => { Keyboard.dismiss(); setActing({ message, place }) })
  const react = useStable((place: string, emoji: string) => {
    void toggleReaction(cache, id, place, emoji, next => api.react(id, place, next)).catch(() => setFailed('The reaction could not be saved. Try again.'))
  })
  const choose = useStable((text: string, tapped: number) => { void sendReply(text, tapped) })
  const spoken = state.messages.findLast(item => item.role === 'assistant')
  useEffect(() => { if (question && calling) endCall() }, [question, calling])

  // What the person sees, for the timings only. This row is the first sign that Kami is working.
  const signShown = (awaiting || generating) && !question
  const sign = currentSign(state, unseen?.id)
  const inView = active && foreground && !calling && !preview
  useLayoutEffect(() => {
    // In the background the app can be ended at any time, so what is measured is saved now.
    if (!inView) { timings.leave(foreground ? id : undefined); return }
    timings.look(id, () => ({ transcript: state, playback, queue, pending: unseen?.id, sign: signShown, emoji: sign?.tool === false, following: () => following.current, connecting }))
  })
  useLayoutEffect(() => () => timings.leave(id), [timings, id])
  const opened = useOpened(api, id, panel, state.messages, places, inView && !loading && !error && !connecting)

  const above = topInset + 16 + (pinned.length ? pinnedHeight : 0)
  const requests = useReveal(scroll, loading ? undefined : reveal?.id, above, () => { following.current = false; setReadingBack(true); revealTaken() }, top => { end.jumped(top); lookAtEnd() })
  // The message can be on an older page.
  useEffect(() => { if (reveal?.seq !== undefined && active && !loading && !older && !error && before !== null && reveal.seq < before) void loadOlder() }, [reveal, active, loading, older, error, before])
  // While a message is sought, the end of the chat is only passed by.
  useReading(id, cache.get(id)?.cursor ?? -1, inView && atEnd && !reveal && !loading && !connecting && Boolean(cache.get(id)))
  // A question has a sheet of its own, which may have been put away.
  useEffect(() => { if (reveal && active && state.questions.some(item => item.callId === reveal.id)) { hideQuestion(''); revealTaken() } }, [reveal, active, state.questions, revealTaken])

  async function action(work: () => Promise<unknown>) {
    setFailed('')
    try { await work() } catch (e) { setFailed(problem(e)) }
  }
  function message(item: Message) {
    const place = places.get(item.id), offer = offers.get(item.id)
    return <MessageView place={place} mark={place === undefined ? undefined : state.marks?.[place]} offer={offer} busy={offer && sending} screenReader={screenReader} frame={opened.frame} react={react} act={act} choose={choose} openLink={openLink} openUpdate={openUpdate} inlineAnchors={item.role === 'assistant' ? anchors : undefined} renderInline={item.role === 'assistant' ? renderBrowsers : undefined} onOpenApp={openApp} api={api} id={id} key={item.id} message={item} results={messageResults(item, state.toolResults)} openImage={setPreview} />
  }

  // A streamed reply renders many times a second; the composer only when its own state changes.
  const fresh = state.messages.length <= 1
  const composer = useMemo(() => renderComposer({ fresh, generation: turn !== null, cancel: () => { if (turn !== null) void action(() => api.stopTurn(id, turn)) },
    questionButton: question && <Button label={t(question.approval ? '查看执行审批' : '回答助手的问题')}
      onPress={() => { Keyboard.dismiss(); hideQuestion('') }}>
      {question.approval ? <ShieldAlert size={19} color={accent} /> : <MessageCircleQuestion size={19} color={accent} />}
    </Button> }), [renderComposer, fresh, turn, question, api, id, t])

  return <>
    <View ref={panel} collapsable={false} style={{ flex: 1 }} onLayout={opened.check}><VideoViewport active={active}><ScrollView ref={scroll} style={{ flex: 1 }} contentContainerStyle={[styles.thread, { paddingTop: topInset + 12 + (pinned.length ? pinnedHeight : 0) }]} keyboardShouldPersistTaps="handled"
      maintainVisibleContentPosition={{ minIndexForVisible: Number(Boolean(lead)) + Number(before !== null) }} scrollEventThrottle={120}
      onScroll={({ nativeEvent: { layoutMeasurement, contentOffset, contentSize } }) => {
        notifyVideoViewport()
        opened.check()
        end.scrolled(contentSize.height, layoutMeasurement.height, contentOffset.y)
        const { below } = end
        if (below < nearEnd) { following.current = true; dragged.current = false }
        else if (dragged.current) following.current = false
        setAway(!following.current && below > 400)
        setReadingBack(!following.current)
        lookAtEnd()
      }}
      onScrollBeginDrag={() => { dragged.current = true; requests.release() }}
      onLayout={({ nativeEvent }) => { end.sized(nativeEvent.layout.height); lookAtEnd(); if (following.current) requestAnimationFrame(() => scroll.current?.scrollToEnd({ animated: false })) }}
      onContentSizeChange={(_width, height) => { end.grew(height); lookAtEnd(); notifyVideoViewport(); opened.check(); if (following.current) scroll.current?.scrollToEnd({ animated: false }) }}>
      {lead}
      {before !== null && <Button label={t('加载更早的消息')} onPress={() => { following.current = false; void loadOlder() }} busy={older} />}
      {loading && <Hint>{t('正在读取会话…')}</Hint>}
      {!!error && <><Hint error>{t(error)}</Hint><Button label={t('重新加载')} onPress={reload} /></>}
      {!loading && !error && !replies.length && !awaiting && !generating && browserCards.cards.length === 0 && !work.last.length && <View style={styles.welcome}>
        <ChiefBit accessibilityLabel={called} state="idle" still={!active} size={184} />
        <Text style={styles.welcomeTitle}>{t('今天想做什么？')}</Text>
      </View>}
      {renderBrowsers(null)}
      <RequestPlaces value={requests}><CardContext.Provider value={cardHost}>{replies.map(item => <Fragment key={item.id}>{message(item)}{item.role !== 'assistant' && renderBrowsers(browserAnchor(item))}
        {work.signIns.get(item.id)?.map(account => <SignInCard key={account} account={account} />)}{work.tasks.get(item.id)?.map(task => <TaskCard key={task} id={task} />)}</Fragment>)}</CardContext.Provider>
      <WaitingApprovalCards chat={id} api={api} cache={cache} drafts={state.waitingDrafts} />
      {work.last.map(task => <TaskCard key={task} id={task} />)}
      {state.waitingDrafts?.map(item => <DraftCard key={item.id + '/' + item.hash} draft={item} api={api} />)}</RequestPlaces>
      {!!unseen?.files.length && <MessageLayout user bubble>
        {unseen.files.map(file => <Text key={file.id} numberOfLines={1} style={s.caption}>{file.name}</Text>)}
        {unseen.replyTo && <Quote quote={unseen.replyTo} />}
        {!!unseen.text && <Text style={s.body}>{unseen.text}</Text>}
      </MessageLayout>}
      {signShown && <TypingBubble label={t('{name} is writing', { name: called })} emoji={sign?.emoji} active={active && foreground} />}
    </ScrollView></VideoViewport>
    {pinned.length > 0 && <PinnedApps apps={pinned} top={topInset} folded={readingBack} onOpen={openApp} />}
    {away && <IconButton label={t('回到最新消息')} style={styles.latestButton}
      onPress={() => { following.current = true; dragged.current = false; setAway(false); setReadingBack(false); setAtEnd(true); scroll.current?.scrollToEnd({ animated: !reduced }) }}><ChevronDown size={21} color={ink} /></IconButton>}</View>
    {queue.length > 0 && <View style={styles.queue}>
      {queue.map(item => <View key={item.id} style={s.row}>
        <Text numberOfLines={1} style={[s.caption, { flex: 1 }]}>{t(item.placement === 'steering' ? '引导中' : '排队中') + ' · '}{messageText(item) || t('附件')}</Text>
        <Pressable accessibilityRole="button" style={styles.steer} onPress={() => action(() => api.updateQueue(id, item.id, true))}><Text style={s.caption}>{t('引导')}</Text></Pressable>
        <IconButton label={t('删除排队消息')} onPress={() => action(() => api.updateQueue(id, item.id, false))}><X size={16} color={muted} /></IconButton>
      </View>)}
    </View>}
    {reconnecting && <View style={{ paddingHorizontal: 20 }}><Hint>{t('正在重新连接…')}</Hint></View>}
    {!!failed && <View style={{ paddingHorizontal: 20 }}><Hint error>{t(failed)}</Hint></View>}
    <AppChatBar chat={id} onOpen={openApp} />
    {!loading && !unavailable && composer}
    {question && active && !preview && question.callId !== closedQuestion && (question.approval
      ? <ApprovalSheet key={question.callId} item={question} close={() => hideQuestion(question.callId)}
        decide={decision => api.answer(id, question.callId, [{ id: 'approval', selected: [decision] }])} />
      : <QuestionSheet key={question.callId} pending={question} close={() => hideQuestion(question.callId)}
        submit={answers => api.answer(id, question.callId, answers)} cancel={() => api.cancelQuestion(id, question.callId)} />)}
    {acting && <MessageActionsSheet message={acting.message} mark={state.marks?.[acting.place]} react={emoji => react(acting.place, emoji)}
      reply={() => quote(quoteOf(acting.message, acting.place))} why={acting.message.role === 'assistant' && acting.message.turn !== undefined ? () => setWhy({ turn: acting.message.turn!, quote: quoteOf(acting.message, acting.place) }) : undefined} close={() => setActing(undefined)} />}
    {why && <WhyThis api={api} chat={id} turn={why.turn} close={() => setWhy(undefined)} onNote={onNote} tell={(text, tapped) => say(text, tapped, true, why.quote)} />}
    {preview && <ImageViewer preview={preview} close={() => setPreview(undefined)} />}
    {calling && active && !question && <VoiceCall api={api} main={id === api.mainSessionId} reply={spoken && { id: spoken.id, text: messageText(spoken) }} busy={awaiting || turn !== null || state.queue.length > 0} send={text => say(text)} close={endCall} />}
  </>
}

const styles = StyleSheet.create({
  latestButton: { position: 'absolute', bottom: 10, alignSelf: 'center', elevation: 4, backgroundColor: '#fff', boxShadow: '0 4px 14px rgba(23,25,28,0.12)' },
  headerLayer: { position: 'absolute', top: 0, left: 0, right: 0 },
  preparation: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 12, paddingVertical: 4, backgroundColor: '#f6f6f7', borderRadius: 14 },
  head: { flexDirection: 'row', alignItems: 'center', height: 64, paddingHorizontal: 16, gap: 6 },
  brandPosition: { position: 'absolute', left: 0, right: 0, top: 4, alignItems: 'center' },
  brandBadge: { alignItems: 'center' },
  brandAvatar: { width: 48, height: 44, alignItems: 'center', justifyContent: 'center' },
  brandNamePlate: { marginTop: -1, height: 28, paddingHorizontal: 12, borderRadius: 16, backgroundColor: '#fff', boxShadow: '0 4px 14px rgba(23,25,28,0.075)' },
  brandStatus: { height: '100%', flexDirection: 'row', alignItems: 'center', justifyContent: 'center', gap: 6 },
  workingDot: { width: 5, height: 5, borderRadius: 3, backgroundColor: ink },
  brandName: { fontSize: 13, lineHeight: 18, fontWeight: '600', color: ink, letterSpacing: -.2 },
  thread: chatThreadStyle,
  welcome: { alignItems: 'center', justifyContent: 'center', flex: 1, minHeight: 160, gap: 9 },
  welcomeTitle: { color: ink, fontSize: 27, fontWeight: '700', letterSpacing: -0.6 },
  emptyChat: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 15, paddingHorizontal: 24, paddingBottom: 24 },
  createError: { alignItems: 'center', gap: 7, maxWidth: 360 },
  composerQuote: { paddingHorizontal: 12, paddingVertical: 6, borderRadius: 17, backgroundColor: glass },
  queue: { marginHorizontal: 20, paddingHorizontal: 10, borderRadius: 13, marginBottom: 6, backgroundColor: glass, borderWidth: 1, borderColor: edge },
  steer: { minHeight: 44, justifyContent: 'center', paddingHorizontal: 6 },
})
