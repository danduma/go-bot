import { AppChatBar } from '../apps/AppChatBar'
import { changeText } from '../apps/changeText'
import { useTransientFeedback } from './useTransientFeedback'
import { BrowserCard } from '../browser/BrowserCard'
import { browserAnchor, useBrowserCards } from '../browser/useBrowserCards'
import type { BrowserEvents } from '../browser/store'
import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import { useChief } from '../bots/chief'
import { FirstActions } from './FirstActions'
import { greetedBy, isGreeting } from './welcome'
import { useLocale } from '../locale'
import { PanelLeft, Phone, X } from 'lucide-react'
import { HarnessAvatar } from '../HarnessAvatar'
import { useChiefState } from '../bots/useChiefState'
import { APIError, logChatTiming, readTranscript, saveReaction, sendMessage, stopTurn, updateQueue } from '../api/controller'
import { MessageBubble } from './ChatContent'
import { partOpacity } from './partOpacity'
import { ApprovalPanel, PermissionPicker } from './PermissionControls'
import { QuestionPanel } from './QuestionPanel'
import { WaitingApprovalCards } from './cards/ApprovalCard'
import { DraftCard } from './cards/DraftCard'
import { useAgentCards } from '../agents/ChatCards'
import { cardReplies } from './cards/replies'
import { CardContext } from './cards/useCards'
import { webCardCalls } from './cards/webCalls'
import { Composer, drafts, messageIds, type ComposerHandle } from './Composer'
import { ModelRequiredDialog } from './ModelRequiredDialog'
import { ModelPicker } from './ModelPicker'
import { ChatOptions } from './ChatOptions'
import { messagePlaces, offeredReplies, quoteOf, toggleReaction, type MessageQuote } from './marks'
import type { MessageCalls } from './MessageParts'
import { TypingBubble } from './TypingBubble'
import { WhyThis } from '../memory/WhyThis'
import { currentSign } from './sign'
import { useAwaited } from './useAwaited'
import { useFirstReminder } from './useFirstReminder'
import { useOpened } from './useOpened'
import { useTextPlayback } from './useTextPlayback'
import { browserTimings } from './timing'
import { platform } from '../platform'
import { PinnedApps } from '../apps/PinnedApps'
import { TopicMenu } from '../topics/TopicMenu'
import { useReading } from '../topics/useReading'
import { useTopics } from '../topics/useTopics'
import { useKnownApps, usePinnedApps } from '../apps/placesContext'
import { VoiceCall } from './VoiceCall'
import { voiceAvailable } from './voice'
import { useStable } from '../useStable'
import { reconnectNoticeDelay, useDelayed } from '../useDelayed'
import { usePlaybackPreference } from './usePlaybackPreference'
import { WorkspaceHeader } from '../layout/WorkspaceHeader'
import { attemptMessage, emptyTranscript, groupAssistantReplies, messageResults, messageText, textMessage, visibleQueue, type Message } from './transcript'
import { prependTranscriptPage, type TranscriptCache } from './transcriptCache'

function greeting() {
  const hour = new Date().getHours()
  if (hour < 12) return 'Good morning'
  if (hour < 18) return 'Good afternoon'
  return 'Good evening'
}

function sendError(error: unknown) {
  if (error instanceof APIError && error.message === 'model_default_required') return 'Set up an endpoint and a default model before creating a chat.'
  if (error instanceof APIError && (error.message === 'model_unconfigured' || error.message === 'model_unavailable')) return 'Choose an available model for this chat.'
  if (error instanceof APIError && error.message === 'host_model_settings_unavailable') return 'The Host could not apply the current model settings. Reopen the account or save the model settings again.'
  if (error instanceof APIError && error.status === 413) return 'The message or its attachments exceed the upload limit.'
  if (error instanceof APIError && error.message === 'invalid_image') return 'An attached image could not be read. Remove it and try again.'
  if (error instanceof APIError && error.status === 404) return 'This chat is no longer available.'
  if (error instanceof APIError && error.status < 500) return 'The message was not accepted. Check it and try again.'
  return 'Delivery could not be confirmed. Check the conversation before sending again.'
}

/** Text another page hands to a chat, as a draft or as a message. */
export type Outgoing = { session: string; text: string; send: boolean; /** Suggestions that this text takes the place of, if untouched. */ others?: string[] }
export type Reveal = { chat: string; id: string; seq?: number }

const watchDrafts = (changed: () => void) => drafts.subscribe(changed)

type ChatProps = {
  /** Set while the chat of an app stands over the running app. */
  onClosePanel?: () => void
  /** Shows a chat, and there a message, request or task. */
  onShow: (chat: string, id?: string, seq?: number) => void
  /** A request, task or message of this chat to bring into view. With `seq` it is a message that can be on an older page. */
  reveal?: Reveal
  revealTaken?: () => void
  outgoing?: Outgoing
  outgoingTaken: () => void
  browserEvents: BrowserEvents
  hidden?: boolean
  userId: string
  cache: TranscriptCache
  id?: string
  drawerOpen: boolean
  filesOverlay: boolean
  settingsVersion: number
  onOpenApp: (id: string) => void
  /** Shows the goals or tasks of a topic. */
  onGoals: (topic: string) => void
  onTasks: (topic: string) => void
  /** Shows a note of the memory. */
  onNote: (path: string) => void
  onSettings: () => void
  onConnections: () => void
  /** Shows where to connect a mailbox. */
  onMail: () => void
  /** Drafts a request for an app where apps are made. */
  onApp: (prompt: string) => void
  isMain: boolean
  /** The main chat has nothing in it but the greeting, with first actions below it if `starters`. */
  onNewcomer?: (starters: boolean) => void
  onOpenMenu: () => void
  onAccepted: (id: string, text: string) => void
  onUnavailable: (id: string) => void
  onTitleRefresh: () => void
  headerActions?: ReactNode
}

export function Chat({ browserEvents, hidden, userId, cache, id, drawerOpen, filesOverlay, settingsVersion, onSettings, onConnections, onMail, onApp, isMain, onNewcomer, onOpenMenu, onAccepted, onUnavailable, onTitleRefresh, headerActions, onOpenApp, onGoals, onTasks, onNote, outgoing, outgoingTaken, reveal, revealTaken, onClosePanel, onShow }: ChatProps) {
  const { t, language } = useLocale()
  const openApp = useStable(onOpenApp)
  const pinned = usePinnedApps(id ?? '', isMain)
  const app = useKnownApps().find(row => row.chat && row.chat === id)
  const showChat = useStable(onShow)
  const topics = useTopics(), slug = isMain || app ? '' : topics.topicOf(id ?? ''), topic = slug ? topics.topics.find(item => item.slug === slug) : undefined
  const timings = useMemo(() => browserTimings(platform.storage + '-chat-timings', timing => logChatTiming(userId, timing)), [userId])
  const cached = id ? cache.get(id) : undefined
  const [transcript, setTranscript] = useState(() => cached?.transcript ?? emptyTranscript())
  const [pending, setPending] = useState<Message[]>([])
  const [failure, setFailure] = useTransientFeedback(id)
  const [why, setWhy] = useState<{ turn: number; quote: MessageQuote }>()
  const [modelRequired, setModelRequired] = useState<'setup' | 'selection'>()
  const [historyError, setHistoryError] = useState('')
  const [connecting, setConnecting] = useState(false)
  const reconnecting = useDelayed(connecting, reconnectNoticeDelay)
  const [loading, setLoading] = useState(Boolean(id && !cached))
  const [optionsOpen, setOptionsOpen] = useState(false)
  const [modelSaving, setModelSaving] = useState(false)
  const [permissionSaving, setPermissionSaving] = useState(false)
  const draftKey = userId + '/' + id
  const submitting = useSyncExternalStore(watchDrafts, () => drafts.isSending(draftKey))
  const [awaitingMessage, setAwaitingMessage] = useState('')
  const [stopping, setStopping] = useState(false)
  const [before, setBefore] = useState<number | null>(() => cached?.before ?? null)
  const [loadingOlder, setLoadingOlder] = useState(false)
  const [olderError, setOlderError] = useState('')
  const [actionId, setActionId] = useState('')
  const [atBottom, setAtBottom] = useState(true)
  const scrollAnchor = useRef<{ height: number; top: number } | null>(null)
  const [loadAttempt, setLoadAttempt] = useState(0)
  const historySignal = useRef<AbortSignal>(undefined)
  const composer = useRef<HTMLTextAreaElement>(null)
  const composerText = useRef<ComposerHandle>(null)
  const scroll = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  const mounted = useRef(false)
  const refresh = useRef(onTitleRefresh)
  refresh.current = onTitleRefresh
  const missing = useRef(onUnavailable)
  missing.current = onUnavailable

  useEffect(() => id ? cache.subscribeNotices(id, setFailure) : undefined, [cache, id, setFailure])
  useEffect(() => { setFailure('') }, [settingsVersion])

  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  useEffect(() => {
    if (!id) return
    const sessionId = id
    const abort = new AbortController()
    historySignal.current = abort.signal
    setLoadingOlder(false)
    const update = () => {
      if (cache.isUnavailable(sessionId)) { missing.current(sessionId); return }
      const entry = cache.get(sessionId)
      if (entry) { setTranscript(entry.transcript); setBefore(entry.before) }
    }
    const unsubscribe = cache.subscribe(sessionId, update)
    const connection = () => setConnecting(cache.connecting)
    const unsubscribeConnection = cache.subscribe('@connection', connection)
    connection()
    const entry = cache.get(sessionId)
    if (entry) {
      cache.keep(sessionId, entry)
      update()
      setLoading(false)
      setHistoryError('')
    } else {
      cache.beginLoad(sessionId)
      setLoading(true)
      setHistoryError('')
      void readTranscript(userId, sessionId, null, abort.signal).then(page => {
        if (abort.signal.aborted) return
        cache.finishLoad(sessionId, page)
        refresh.current()
      }).catch(error => {
        if (abort.signal.aborted) return
        cache.cancelLoad(sessionId)
        if (error instanceof APIError && error.status === 404) missing.current(sessionId)
        else setHistoryError('Chat history could not be loaded.')
      }).finally(() => { if (!abort.signal.aborted) setLoading(false) })
    }
    return () => { abort.abort(); unsubscribe(); unsubscribeConnection(); cache.cancelLoad(sessionId) }
  }, [cache, id, loadAttempt, userId])

  const pendingMessages = pending.filter(item => !transcript.messages.some(message => message.id === item.id))
  const displayedMessages = useMemo(() => {
    const messages = [...transcript.messages, ...pending.filter(item => !transcript.messages.some(message => message.id === item.id))]
    const draft = transcript.draft ? attemptMessage(transcript.draft) : null
    if (draft) messages.push(draft)
    return messages
  }, [transcript.messages, transcript.draft, pending])
  const queue = visibleQueue(transcript, displayedMessages)
  const draft = transcript.draft ? attemptMessage(transcript.draft) : null
  const playbackAllowed = usePlaybackPreference()
  const playback = useTextPlayback(userId + '/' + id, displayedMessages,
    playbackAllowed && !hidden && !loading && !connecting, transcript.streamEpoch)
  const [pageVisible, setPageVisible] = useState(!document.hidden)
  useEffect(() => { const changed = () => setPageVisible(!document.hidden); document.addEventListener('visibilitychange', changed); return () => document.removeEventListener('visibilitychange', changed) }, [])
  const browserCards = useBrowserCards(browserEvents, Boolean(id) && !hidden && !drawerOpen && !filesOverlay && pageVisible, browserAnchor(playback.messages.at(-1)), id ?? '')
  const { called } = useChief()
  const grouped = groupAssistantReplies(playback.messages)
  const activeTurn = transcript.activeTurn
  const newcomer = isMain && Boolean(id) && !hidden && !loading && !historyError && before === null && transcript.messages.length <= 1 && activeTurn === null && pendingMessages.length === 0
  const starters = newcomer && transcript.messages.length === 1 && isGreeting(transcript.messages[0])
  const reminded = useFirstReminder(userId, starters && pageVisible) && starters
  const welcome = t("Hi, I'm {name}, and it's lovely to meet you!", { name: called })
  const reminder = t("Whenever you're ready, just say hello. Tell me about a goal, or ask me to remember something or make you a small app.")
  const replies = isMain && before === null ? greetedBy(grouped, called, reminded ? reminder : welcome) : grouped
  const { cards, store: browsers, dismiss: dismissBrowser, anchors } = browserCards
  const renderBrowsers = useCallback((after: string | null) => cards.filter(card => card.after === after).map(card => <BrowserCard key={card.key} store={browsers} browserKey={card.key} onClose={() => dismissBrowser(card.key)} t={t} />), [cards, browsers, dismissBrowser, t])
  const agentCards = useAgentCards(id ?? '', replies, transcript.toolResults, activeTurn)
  const hasReply = activeTurn !== null && replies.some(message => message.role === 'assistant' && message.turn === activeTurn)
  const awaiting = useAwaited(transcript, awaitingMessage, connecting)
  const waiting = activeTurn !== null ? !hasReply && transcript.questions.length === 0
    : awaiting
  const chiefState = useChiefState(id ?? '', transcript, waiting)
  const generating = (activeTurn !== null || playback.pending) && transcript.questions.length === 0
  useEffect(() => { if (newcomer) onNewcomer?.(starters) }, [newcomer, starters, onNewcomer])
  const showWelcome = browserCards.cards.length === 0 && !agentCards.last.length && !loading && !historyError && transcript.messages.length === 0 && pendingMessages.length === 0 &&
    !draft && !waiting && activeTurn === null && transcript.questions.length === 0
  useEffect(() => {
    if (awaitingMessage && !awaiting) setAwaitingMessage('')
  }, [awaitingMessage, awaiting])
  useEffect(() => {
    setPending(items => {
      const remaining = items.filter(item => !transcript.messages.some(message => message.id === item.id))
      return remaining.length === items.length ? items : remaining
    })
  }, [transcript.messages])
  useEffect(() => {
    if (!hidden && !drawerOpen && !filesOverlay && window.matchMedia('(min-width: 681px)').matches &&
        (document.activeElement === document.body || document.activeElement === composer.current)) {
      composer.current?.focus({ preventScroll: true })
    }
  }, [showWelcome, hidden, drawerOpen, filesOverlay])
  useLayoutEffect(() => {
    const panel = scroll.current
    if (!panel) return
    if (scrollAnchor.current) {
      panel.scrollTop = scrollAnchor.current.top + panel.scrollHeight - scrollAnchor.current.height
      scrollAnchor.current = null
    } else if (following.current) {
      panel.scrollTop = panel.scrollHeight
    }
  }, [transcript, playback.messages, pending.length, waiting, browserCards.cards.length, agentCards.count])

  async function loadOlder() {
    const entry = id ? cache.get(id) : undefined
    const signal = historySignal.current
    if (!id || !entry || !signal || entry.before === null || loadingOlder) return
    setLoadingOlder(true)
    setOlderError('')
    try {
      const page = await readTranscript(userId, id, entry.before, signal)
      if (signal.aborted || cache.get(id) !== entry) return
      const panel = scroll.current
      if (panel) scrollAnchor.current = { height: panel.scrollHeight, top: panel.scrollTop }
      prependTranscriptPage(entry, page)
      setBefore(entry.before)
      setTranscript(entry.transcript)
    } catch {
      if (!signal.aborted) setOlderError('Older messages could not be loaded.')
    } finally {
      if (!signal.aborted) setLoadingOlder(false)
    }
  }

  async function queueAction(messageId: string, action: 'steer' | 'delete') {
    if (!id || actionId) return
    setActionId(messageId)
    setFailure('')
    try {
      await updateQueue(userId, id, messageId, action)
    } catch {
      if (mounted.current) setFailure('The queued message could not be updated.')
    } finally {
      if (mounted.current) setActionId('')
    }
  }

  async function stopGenerating() {
    if (!id || activeTurn === null || stopping) return
    setStopping(true)
    try {
      await stopTurn(userId, id, activeTurn)
    } catch {
      if (mounted.current) setFailure('Generation could not be stopped.')
    } finally {
      if (mounted.current) setStopping(false)
    }
  }

  const [calling, setCalling] = useState(false)
  const places = useMemo(() => messagePlaces(transcript.messages), [transcript.messages])
  const offers = offeredReplies(replies, places, transcript.marks, activeTurn === null && !playback.pending && !awaitingMessage && !queue.length)
  const spoken = transcript.messages.filter(message => message.role === 'assistant').at(-1)
  useEffect(() => { if (transcript.questions.length) setCalling(false) }, [transcript.questions.length])
  useEffect(() => {
    if (!outgoing || outgoing.session !== id || loading || hidden) return
    outgoingTaken()
    if (outgoing.send) void deliver(outgoing.text, []).then(sent => { if (!sent) composerText.current?.restore(outgoing.text) })
    else { composerText.current?.suggest(outgoing.text, outgoing.others ?? []); composer.current?.focus() }
  }, [outgoing, id, loading, hidden])

  // What the person sees, for the timings only. The dots are the first sign that Kami is working.
  const signShown = !loading && !historyError && (waiting || generating)
  const sign = currentSign(transcript, pendingMessages.at(-1)?.id ?? awaitingMessage)
  const inView = !hidden && !drawerOpen && !filesOverlay && !calling && pageVisible
  useLayoutEffect(() => {
    if (!id) return
    if (!inView) { timings.leave(id); return }
    timings.look(id, () => ({ transcript, playback, queue, sign: signShown, emoji: sign?.tool === false, following: () => following.current, connecting,
      opacity: part => partOpacity(scroll.current, part) }))
  })
  useLayoutEffect(() => id ? () => timings.leave(id) : undefined, [timings, id])
  useOpened(userId, id, scroll, transcript.messages, replies, places, inView && !loading && !historyError && !connecting)
  // While a message is sought, the end of the chat is only passed by.
  useReading(id ?? '', id ? cache.get(id)?.cursor ?? -1 : -1, inView && atBottom && !reveal && !loading && !historyError && !connecting)

  /** `tapped` is when the person sent it by hand, if they did. */
  async function deliver(text: string, files: File[], tapped?: number, fromCard = false, replyTo?: MessageQuote) {
    if (!id || (!text && !files.length) || modelSaving || permissionSaving || loading || historyError || !drafts.startSending(draftKey)) return false
    setFailure('')
    const messageId = messageIds.next(draftKey, text, files, replyTo?.messageId)
    if (tapped !== undefined) timings.tap(id, messageId, tapped, transcript, files.length > 0)
    const showImmediately = transcript.activeTurn === null && transcript.queue.length === 0 && pendingMessages.length === 0
    if (showImmediately && !files.length) {
      following.current = true
      setAwaitingMessage(messageId)
      setPending(items => [...items, { ...textMessage(messageId, text), replyTo }])
    }
    try {
      const { messageId: accepted } = await sendMessage(userId, id, text, files, messageId, fromCard, replyTo?.messageId)
      onAccepted(id, text)
      if (showImmediately && files.length && mounted.current) setAwaitingMessage(accepted)
      else if (accepted !== messageId && mounted.current) { // An older Host chooses its own IDs.
        setAwaitingMessage(current => current === messageId ? accepted : current)
        setPending(items => items.map(item => item.id === messageId ? { ...textMessage(accepted, text), replyTo } : item))
      }
      return true
    } catch (error) {
      if (cache.hasMessage(id, messageId)) { onAccepted(id, text); return true } // Only the answer was lost.
      messageIds.failed(draftKey, messageId, text, files, replyTo?.messageId)
      timings.failed(messageId)
      if (mounted.current) {
        setAwaitingMessage(current => current === messageId ? '' : current)
        setPending(items => items.filter(item => item.id !== messageId))
      }
      cache.notice(id, sendError(error))
      if (mounted.current) {
        if (error instanceof APIError && ['model_unconfigured', 'model_unavailable', 'model_default_required'].includes(error.message)) {
          setModelRequired(error.message === 'model_unavailable' ? 'selection' : 'setup')
        }
      }
      return false
    } finally {
      drafts.stopSending(draftKey)
      if (mounted.current) composer.current?.focus({ preventScroll: true })
    }
  }

  const sendDraft = useStable((text: string, files: File[], tapped: number, replyTo?: MessageQuote) => deliver(text, files, tapped, false, replyTo))
  const sendReply = useStable((text: string, tapped: number) => deliver(text, [], tapped, true))
  const messageCalls = useMemo((): MessageCalls => ({
    react: (messageId, emoji) => {
      if (id) void toggleReaction(cache, id, messageId, emoji, next => saveReaction(userId, id, messageId, next)).catch(() => cache.notice(id, 'The reaction could not be saved. Try again.'))
    },
    reply: (message, messageId) => { composerText.current?.quote(quoteOf(message, messageId)); composer.current?.focus() },
    show: messageId => [...scroll.current?.querySelectorAll<HTMLElement>('[data-place]') ?? []].find(item => item.dataset.place === messageId)
      ?.scrollIntoView({ block: 'center', behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth' }),
    // Kami wrote these words, so they are sent like those of a card.
    choose: (text, tapped) => { void sendReply(text, tapped) },
    why: (message, messageId) => setWhy({ turn: message.turn!, quote: quoteOf(message, messageId) }),
    open: link => showChat(link.sessionId, link.messageId, link.seq),
    update: ({ messageId, seq }) => { if (id) showChat(id, messageId, seq) },
  }), [cache, id, userId, sendReply, showChat])
  const openConnections = useStable(onConnections)
  const cardCalls = useMemo(() => webCardCalls(userId, cache, id ?? ''), [userId, cache, id])
  const answered = useMemo(() => cardReplies([...transcript.messages, ...pending], transcript.queue, transcript.toolResults, t, language),
    [transcript.messages, transcript.queue, transcript.toolResults, pending, t, language])
  const cardsActive = !hidden && pageVisible
  const cardHost = useMemo(() => ({ calls: cardCalls, replies: answered, active: cardsActive, busy: submitting || modelSaving || permissionSaving, send: sendReply, openConnections }),
    [cardCalls, answered, cardsActive, submitting, modelSaving, permissionSaving, sendReply, openConnections])
  const stopReply = useStable(() => { void stopGenerating() })
  const followEnd = useCallback(() => {
    const panel = scroll.current
    if (panel && following.current) panel.scrollTop = panel.scrollHeight
  }, [])

  // Cards above it may still be loading, and would push it away until the person moves the chat.
  const heldInView = useRef<() => void>(undefined)
  useEffect(() => () => heldInView.current?.(), [])
  function keepInView(item: HTMLElement) {
    heldInView.current?.()
    const center = () => { if (item.isConnected) item.scrollIntoView({ block: 'center' }) }
    const moved = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const
    const growth = new ResizeObserver(center), end = () => { growth.disconnect(); clearTimeout(timer); moved.forEach(type => document.removeEventListener(type, end)) }
    const timer = setTimeout(end, 2000)
    moved.forEach(type => document.addEventListener(type, end, { passive: true }))
    if (item.parentElement) growth.observe(item.parentElement)
    center(); heldInView.current = end
  }
  // Requests load on their own, so this is tried again whenever something may have come.
  const showRequest = useStable(() => {
    if (!reveal || reveal.chat !== id || hidden || loading) return
    const item = [...document.querySelectorAll<HTMLElement>('.workspace :is([data-request], [data-place])')].find(item => item.dataset.request === reveal.id || item.dataset.place === reveal.id)
    if (!item) {
      if (reveal.seq !== undefined && before !== null && reveal.seq < before && !olderError) void loadOlder()
      return
    }
    if (!item.hasAttribute('tabindex')) item.tabIndex = -1 // A message takes the focus only when it is sought.
    following.current = false
    item.focus({ preventScroll: true })
    keepInView(item)
    revealTaken?.()
  })
  useEffect(() => { if (reveal) showRequest() })
  // It may have been answered meanwhile, and must not pull the chat about later.
  useEffect(() => {
    if (!reveal || !revealTaken) return
    const timer = setTimeout(revealTaken, 10_000)
    return () => clearTimeout(timer)
  }, [reveal, revealTaken, before])
  const approvalsChanged = useCallback(() => { followEnd(); showRequest() }, [followEnd, showRequest])

  return (
    <main className="workspace" hidden={hidden} inert={drawerOpen || filesOverlay}>
      <WorkspaceHeader title={isMain ? 'Main chat' : 'Kami Chat'} name={app?.title ?? (topic && (topics.titleOf(id ?? '') || t('New chat')))} actions={!onClosePanel && headerActions} start={<>
        {onClosePanel ? <button className="icon-button" type="button" onClick={onClosePanel} aria-label={changeText(language, 'close')} title={changeText(language, 'close')}><X size={18} /></button>
        : <button className="icon-button drawer-toggle" type="button" onClick={onOpenMenu} aria-controls="chat-sidebar" aria-label={t('Open chats')} title={t('Open chats')}><PanelLeft size={18} /></button>}
        {topic && id && <TopicMenu key={topic.slug} userId={userId} topic={topic} chat={id} go={{ chat: showChat, goals: onGoals, tasks: onTasks, app: openApp }} />}
        <ChatOptions open={optionsOpen} setOpen={setOptionsOpen}>
        <ModelPicker generating={activeTurn !== null} userId={userId} id={id} settingsVersion={settingsVersion} onSettings={onSettings} onSaving={setModelSaving} />
        {id && <PermissionPicker key={id} userId={userId} sessionId={id} streamState={transcript.permission}
          disabled={activeTurn !== null || submitting} onSaving={setPermissionSaving} />}
        </ChatOptions>
        {id && voiceAvailable && <button type="button" className="icon-button" aria-label={t('Talk to {name}', { name: called })} title={t('Talk to {name}', { name: called })} onClick={() => { composerText.current?.stopDictation(); setCalling(true) }}><Phone size={18} /></button>}
      </>} />
      {modelRequired && <ModelRequiredDialog selection={modelRequired === 'selection'} onClose={() => setModelRequired(undefined)}
        onSettings={() => { setModelRequired(undefined); onSettings() }} onChoose={() => {
          setModelRequired(undefined); setOptionsOpen(true); requestAnimationFrame(() => document.querySelector<HTMLButtonElement>('.model-picker-trigger')?.click())
        }} />}
      {why && id && <WhyThis userId={userId} chat={id} turn={why.turn} close={() => setWhy(undefined)} onNote={onNote} tell={(text, tapped) => deliver(text, [], tapped, true, why.quote)} />}
      {calling && <VoiceCall reply={spoken && { id: spoken.id, text: messageText(spoken) }} busy={Boolean(awaitingMessage) || activeTurn !== null || transcript.queue.length > 0} send={text => deliver(text, [])} close={() => setCalling(false)} />}
      {!id ? (
        <div className="chat-empty">
          <HarnessAvatar className="welcome-avatar" size={128} state="idle" />
        </div>
      ) : (
        <div className={'conversation' + (showWelcome ? ' is-welcome' : '') + (pinned.length ? ' has-pinned-apps' : '')}>
          {pinned.length > 0 && <PinnedApps apps={pinned} folded={!atBottom} onOpen={openApp} />}
          <div className="welcome-copy" aria-hidden={!showWelcome}>
            <HarnessAvatar className="welcome-avatar" size={128} state="idle" />
            <h1>{t(greeting())}</h1>
            <p>{t('How can I help you today?')}</p>
          </div>
          <div className="transcript-scroll" ref={scroll} onScroll={event => {
            const panel = event.currentTarget
            following.current = panel.scrollHeight - panel.scrollTop - panel.clientHeight < 88
            setAtBottom(following.current)
          }}>
            <div className="transcript" aria-label={t('Conversation')}>
              {loading && <p className="chat-status" role="status">{t('Loading chat…')}</p>}
              {historyError && <div className="chat-status" role="alert">{t(historyError)} <button type="button" className="text-button" onClick={() => setLoadAttempt(attempt => attempt + 1)}>{t('Retry')}</button></div>}
              {before !== null && <div className="history-actions">
                <button type="button" className="text-button" onClick={() => { void loadOlder() }} disabled={loadingOlder}>
                  {loadingOlder ? t('Loading…') : t('Load earlier messages')}
                </button>
                {olderError && <p className="feedback" role="alert">{t(olderError)}</p>}
              </div>}
              {renderBrowsers(null)}
              <CardContext.Provider value={cardHost}>{replies.map(message => <Fragment key={message.id}><MessageBubble inlineAnchors={message.role === 'assistant' ? anchors : undefined} renderInline={message.role === 'assistant' ? renderBrowsers : undefined} message={message} place={places.get(message.id)} mark={transcript.marks?.[places.get(message.id) ?? '']} offer={offers.get(message.id)} busy={offers.has(message.id) && submitting} calls={messageCalls} onOpenApp={openApp} tools={messageResults(message, transcript.toolResults)} userId={userId} sessionId={id} />{message.role !== 'assistant' && renderBrowsers(browserAnchor(message))}{agentCards.after(message.id)}</Fragment>)}</CardContext.Provider>
              {starters && <FirstActions onMail={onMail} onApp={onApp} onDraft={(prompt, others) => { composerText.current?.suggest(prompt, others); composer.current?.focus() }} />}
              {id && <WaitingApprovalCards chat={id} userId={userId} cache={cache} drafts={transcript.waitingDrafts} onChange={approvalsChanged} />}
              {agentCards.last}
              {transcript.waitingDrafts?.map(item => <DraftCard key={item.id + '/' + item.hash} draft={item} userId={userId} />)}
              {signShown && <div className={waiting ? 'generation-row' : 'generation-row generation-follow'} role="status">
                <HarnessAvatar className="reply-mark" size={30} state={chiefState} shifts={isMain} />
                <TypingBubble label={t('{name} is writing', { name: called })} emoji={sign?.emoji} />
              </div>}
            </div>
          </div>
          <div className="chat-input">
            {app && <AppChatBar app={app} onOpen={onClosePanel ? undefined : openApp} />}
            {reconnecting && <p className="chat-status reconnecting" role="status">{t('Reconnecting…')}</p>}
            {failure && <p className="feedback" role="alert">{t(failure)}</p>}
            {!atBottom && <button type="button" className="text-button" onClick={() => {
              const panel = scroll.current
              if (panel) panel.scrollTop = panel.scrollHeight
            }}>{t('Back to latest')}</button>}
            {queue.length > 0 && <ul className="message-queue" aria-label={t('Queued messages')}>
              {queue.map(item => <li key={item.id}>
                <span className="queue-summary">{messageText(item) || t('Attachment')}</span>
                {item.placement === 'steering' ? <small>{t('Waiting to steer')}</small> : <>
                  <button type="button" className="text-button" disabled={actionId === item.id}
                    onClick={() => { void queueAction(item.id, 'steer') }}>{t('Steer')}</button>
                  <button type="button" className="text-button" disabled={actionId === item.id}
                    onClick={() => { void queueAction(item.id, 'delete') }}>{t('Delete')}</button>
                </>}
              </li>)}
            </ul>}
            {id && transcript.questions.length > 0 && <div className="question-dock">
              {transcript.questions.map(item => item.approval
                ? <ApprovalPanel key={item.callId} item={item} userId={userId} sessionId={id} />
                : <QuestionPanel key={item.callId} item={item} userId={userId} sessionId={id} />)}
            </div>}
            <Composer handle={composerText} input={composer} draftKey={draftKey} submitting={submitting} blocked={modelSaving || permissionSaving || loading || Boolean(historyError)}
              generating={activeTurn !== null} stopping={stopping} deliver={sendDraft} stop={stopReply} onProblem={setFailure} onResize={followEnd} />
          </div>
        </div>
      )}
    </main>
  )
}
