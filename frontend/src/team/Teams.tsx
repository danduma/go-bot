import { DefinitionLibrary, TeamModal } from './DefinitionLibrary'
import { TeamActions } from './TeamActions'
import { TeamSetup, type SetupMode } from './TeamSetup'
import { CompanionImage } from '../companions/Companion'
import { companionId } from '../companions/catalog'
import { useCallback, useEffect, useLayoutEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ArrowLeft, ChevronDown, Edit3, LoaderCircle, MessageCircle, Network, Paperclip, Plus, RotateCcw, Send, Users, X, Settings2 } from 'lucide-react'
import { MarkdownText } from '../chat/MarkdownText'
import { type Bot, type Engine, type Interaction, type Message, type Run, type Team, type TeamEvent, type TeamRequest, type TeamView, type TeamWatch, type TeamQuestion, availableTeams, loadMessagePage, mergeMessages, runLabels, teamPath, terminal, write } from './types'
import { addMessageFiles, clipboardMessageFiles, isMessageImage } from '../chat/attachments'
import { MentionInput } from './MentionInput'
import { changeMentionText, emptyMentionDraft, mentionTargets, type MentionDraft } from './mentions'
import { TeamFlow } from './TeamFlow'
import { MessageContent, AttachmentContent } from '../chat/ChatContent'
import type { Message as NativeMessage, FileRef } from '../chat/transcript'
import { groupTimeline, type Presentation } from './presentations'
import { SidebarResizeHandle } from '../sessions/SidebarResizeHandle'
import './team.css'

function sidebarMaximum(root: HTMLElement) {
  const flowWidth = window.innerWidth >= 1280 && root.classList.contains('teams-with-flow') ? 310 : 0
  return Math.max(220, Math.min(480, root.clientWidth - flowWidth - 480))
}

type Props = { active?:boolean; onRemember?:(id:string)=>void; request: TeamRequest; watch: TeamWatch; userId:string; renderPresentation?:(props:{message:NativeMessage;userId:string;sessionId:string;fileBase:string})=>ReactNode; renderAttachment?:(props:{file:FileRef;kind:'image'|'file';name:string;userId:string;sessionId:string;fileBase:string})=>ReactNode; t: (text: string) => string; renderMarkdown?: (text: string) => ReactNode; initialTeamId?: string; onSelect?: (id: string) => void }

export function Teams({ active: visible = true, onRemember, request, watch, userId, renderPresentation = props=><MessageContent {...props} tools={{}} onOpenSpace={()=>{}}/>, renderAttachment = props=><AttachmentContent {...props}/>, t, renderMarkdown = text => <MarkdownText text={text} />, initialTeamId, onSelect }: Props) {
  const visibleRef=useRef(visible);visibleRef.current=visible
  const [membersOpen, setMembersOpen] = useState(true)
  const membersListId = useId()
  const scrollPosition=useRef({top:0,pinned:true})
  const [flowMode, setFlowMode] = useState<'auto' | 'open' | 'closed'>('auto')
  const [teams, setTeams] = useState<Team[]>([]), [teamId, setTeamId] = useState(initialTeamId ?? '')
  const [view, setView] = useState<TeamView>(), [conversationId, setConversationId] = useState('')
  const [messages, setMessages] = useState<Message[]>([]), [before, setBefore] = useState('')
  const [presentations,setPresentations]=useState<Presentation[]>([])
  const [engines, setEngines] = useState<Engine[]>([]), [setup, setSetup] = useState<SetupMode>(), [libraryOpen,setLibraryOpen]=useState(false)
  const [choosingPrivate, setChoosingPrivate] = useState(false)
  const [draftState, setDraftState] = useState<MentionDraft>(emptyMentionDraft), [uploads, setUploads] = useState<File[]>([])
  const draft = draftState.text
  const [error, setError] = useState(''), [sending, setSending] = useState(false), [saving, setSaving] = useState(false), [loading, setLoading] = useState(true)
  const [live, setLive] = useState<Record<string, { text: string; reasoning: string; tool: string }>>({})
  const [interactions, setInteractions] = useState<Record<string, Interaction[]>>({}), [mobileChat, setMobileChat] = useState(false)
  const messageRows = useRef(messages); messageRows.current = messages
  const current = useRef({ teamId, conversationId,kind:undefined as 'group'|'direct'|undefined }); current.current = { teamId, conversationId,kind:view?.conversations.find(row=>row.id===conversationId)?.kind }
  const scroll = useRef<HTMLDivElement>(null), fileInput = useRef<HTMLInputElement>(null)
  const conversation = view?.conversations.find(row => row.id === conversationId)
  const bot = view?.bots.find(row => row.id === conversation?.botId)
  const recipients = conversation?.kind === 'group' ? mentionTargets(draftState, view?.bots ?? []) : []
  const runs = view?.runs.filter(row => row.conversationId === conversationId && !row.supersededBy) ?? []
  const active = runs.filter(row => !terminal(row))
  const [executionNotice, setExecutionNotice] = useState<TeamEvent>()
  useEffect(() => { if (!executionNotice) return; const timer = setTimeout(() => setExecutionNotice(undefined), 3000); return () => clearTimeout(timer) }, [executionNotice])
  useEffect(() => { if (!error) return; const timer = setTimeout(() => setError(''), 3000); return () => clearTimeout(timer) }, [error])
  useEffect(() => { setExecutionNotice(undefined) }, [teamId, conversationId])

  useEffect(()=>{onRemember?.(teamId)},[teamId,onRemember])

  const refresh = useCallback(async (id: string) => {
    const next = await request<TeamView>(teamPath(id))
    if (current.current.teamId !== id) return
    setView(next)
    const pending = new Set(next.runs.filter(row => !terminal(row)).map(row => row.id))
    setLive(old => Object.fromEntries(Object.entries(old).filter(([id]) => pending.has(id))))
    setConversationId(old => next.conversations.some(row => row.id === old) ? old : next.conversations.find(row => row.kind === 'group')?.id ?? '')
  }, [request])
  const refreshPresentations = useCallback(async (id: string) => {
    const cid=current.current.conversationId;if(!cid)return
    const result = await request<{ presentations: Presentation[] }>(teamPath(id) + '/conversations/'+cid+'/presentations')
    if (current.current.teamId === id&&current.current.conversationId===cid) setPresentations(result.presentations)
  }, [request])
  const refreshMessages = useCallback(async (id: string, cid: string, older = '', initial = false) => {
    const page = await loadMessagePage(request, teamPath(id) + '/conversations/' + cid + '/messages', initial ? [] : messageRows.current, older)
    if (current.current.teamId !== id || current.current.conversationId !== cid) return
    setMessages(old => mergeMessages(old, page.messages)); if (older || initial) setBefore(page.before)
  }, [request])
  const messageRefresh = useRef(refreshMessages); messageRefresh.current = refreshMessages

  useEffect(() => {
    let disposed = false
    Promise.all([request<{ teams: Team[] }>('/v1/teams'), request<{ engines: Engine[] }>('/v1/teams/engines')]).then(([list, connections]) => {
      if (disposed) return
      setTeams(availableTeams(list.teams)); setEngines(connections.engines)
      setTeamId(old => availableTeams(list.teams).some(row => row.id === old) ? old : availableTeams(list.teams)[0]?.id ?? '')
    }).catch(() => { if (!disposed) setError(t('Could not load teams.')) }).finally(() => { if (!disposed) setLoading(false) })
    return () => { disposed = true }
  }, [request, t])

  useEffect(()=>{
    const abort=new AbortController()
    void watch('',abort.signal,event=>{
      if(!['changed','deleted','resync'].includes(event.type))return
      void request<{teams:Team[]}>('/v1/teams').then(result=>{if(!abort.signal.aborted)setTeams(availableTeams(result.teams))}).catch(()=>{})
      if(event.type==='deleted'&&event.teamId===current.current.teamId)selectTeam('')
    })
    return ()=>abort.abort()
  },[request,watch])

  useEffect(() => {
    setView(undefined); setPresentations([]); setMessages([]); setConversationId(''); setLive({}); setDraft(''); setUploads([]); setError('')
    scrollPosition.current={top:0,pinned:true}
  },[teamId])

  useEffect(() => {
    if (!visible || !teamId) return
    const abort = new AbortController()
    let refreshTimer: ReturnType<typeof setTimeout> | undefined
    const update = () => {
      if (refreshTimer || abort.signal.aborted) return
      refreshTimer = setTimeout(() => { refreshTimer = undefined; void refresh(teamId).then(() => {
        const cid = current.current.conversationId; if (cid) return messageRefresh.current(teamId, cid)
      }).catch(() => { if (!abort.signal.aborted) setError(t('Could not refresh this team.')) }) }, 100)
    }
    void refresh(teamId).catch(() => { if (!abort.signal.aborted) setError(t('Could not load this team.')) })
    const consume = (event: TeamEvent) => {
      if (abort.signal.aborted) return
      if(event.type==='deleted')return
      if (event.type === 'execution.notice') { if (event.conversationId === current.current.conversationId) setExecutionNotice(event); return }
      if(event.type==='presentation'&&!event.teamId&&current.current.kind!=='direct')return
      if (event.type === 'presentation' || event.type === 'resync') {
        void refreshPresentations(teamId).catch(() => { if (!abort.signal.aborted) setError(t('File unavailable.')) })
        if (event.type === 'presentation') return
      }
      if (event.type !== 'live') { if (event.type === 'resync') setLive({}); update(); return }
      if (!event.runId || !event.live) return
      const id = event.runId, frame = event.live
      setLive(old => {
        const row = old[id] ?? { text: '', reasoning: '', tool: '' }
        const next = { ...row }
        if (frame.type === 'text.delta') next.text = (row.text + (frame.text ?? '')).slice(-100_000)
        if (frame.type === 'reasoning.delta') next.reasoning = (row.reasoning + (frame.text ?? '')).slice(-50_000)
        if (frame.type === 'tool.started') next.tool = frame.label ?? ''
        return { ...old, [id]: next }
      })
    }
    // This only attaches a local page listener. The account Host connection
    // keeps receiving Team events while this component is unmounted.
    void watch(teamId, abort.signal, consume)

    return () => { abort.abort(); clearTimeout(refreshTimer) }
  }, [visible, teamId, refresh, refreshPresentations, watch, t])

  useEffect(() => {
    setMessages([]); setBefore(''); setUploads([]); setInteractions({}); setError('')
    if (teamId && conversationId) void messageRefresh.current(teamId, conversationId, '', true).catch(() => setError(t('Could not load messages.')))
  }, [teamId, conversationId, t])
  const waiting = active.filter(row => row.status === 'waiting_input').map(row => row.id).join(',')
  useEffect(() => {
    if (!teamId || !waiting) return
    const abort = new AbortController()
    for (const id of waiting.split(',')) void request<{ interactions: Interaction[] }>(teamPath(teamId) + '/runs/' + id + '/interactions', { signal: abort.signal }).then(result => { if (!abort.signal.aborted) setInteractions(old => ({ ...old, [id]: result.interactions })) }).catch(() => {})
    return () => abort.abort()
  }, [teamId, waiting, request])
  useLayoutEffect(()=>{if(visible&&scroll.current){const saved=scrollPosition.current;scroll.current.scrollTop=saved.pinned?scroll.current.scrollHeight:saved.top}},[visible,libraryOpen])
  useEffect(() => { if(visible&&scrollPosition.current.pinned)scroll.current?.scrollTo({ top: scroll.current.scrollHeight, behavior: 'auto' }) }, [visible, conversationId, messages.at(-1)?.id, active.map(row => live[row.id]?.text.length ?? 0).join(',')])

  useEffect(() => { if (initialTeamId) setTeamId(initialTeamId) }, [initialTeamId])

  function setDraft(text: string) { setDraftState(old => changeMentionText(old, text)) }
  function selectTeam(id: string) { current.current = { teamId: id, conversationId: '', kind:undefined }; setMessages([]); setView(undefined); setConversationId(''); setSetup(undefined); setChoosingPrivate(false); setTeamId(id); setMobileChat(false); if(visibleRef.current)onSelect?.(id) }
  function selectConversation(id: string) {
    setMobileChat(true)
    if (id === conversationId) return
    scrollPosition.current={top:0,pinned:true}
    current.current = { teamId, conversationId: id,kind:view?.conversations.find(row=>row.id===id)?.kind }; setMessages([]); setBefore(''); setDraft(''); setUploads([]); setInteractions({}); setConversationId(id)
  }
  async function newPrivateChat(botId: string) {
    if (saving) return
    setError(''); setSaving(true)
    try { const chat = await request<{ id: string }>(teamPath(teamId) + '/conversations', write('POST', { botId })); await refresh(teamId); setChoosingPrivate(false); selectConversation(chat.id) }
    catch { setError(t('Could not create private chat.')) } finally { setSaving(false) }
  }
  async function answerInteraction(run: Run, item: Interaction, answers: Record<string, string[]>) {
    await request(teamPath(teamId) + '/runs/' + run.id + '/interactions', write('POST', { id: item.id, answers }))
    setInteractions(old => ({ ...old, [run.id]: old[run.id]?.filter(row => row.id !== item.id) ?? [] }))
    await refresh(teamId)
  }
  useEffect(() => {
    setPresentations([])
    if(teamId&&conversationId)void refreshPresentations(teamId).catch(()=>setError(t('File unavailable.')))
  },[teamId,conversationId,refreshPresentations,t])
  async function answerQuestion(id: string, text: string) { await request(teamPath(teamId) + '/questions/' + id + '/answer', write('POST', { text })); await refresh(teamId) }
  async function cancelQuestion(id: string) { await request(teamPath(teamId) + '/questions/' + id + '/cancel', { method: 'POST' }); await refresh(teamId) }
  async function send(event: FormEvent) {
    event.preventDefault(); if ((!draft.trim() && !uploads.length) || sending || !conversation) return
    const id = teamId, cid = conversationId
    setSending(true); setError('')
    const content = draft.trim() ? [{ type: 'text', text: draft }] : []
    const body = new FormData()
    body.append('content', JSON.stringify({ content, targets: conversation.kind === 'direct' ? [] : recipients }))
    for (const file of uploads) body.append(isMessageImage(file) ? 'images' : 'files', file)
    const targets = conversation.kind === 'direct' ? [] : recipients
    try {
      const result = await request<{ message: Message }>(teamPath(id) + '/conversations/' + cid + '/messages', uploads.length ? { method: 'POST', body } : write('POST', { content, targets }))
      if (current.current.teamId === id && current.current.conversationId === cid) { setMessages(old => mergeMessages(old, [result.message])); setDraft(''); setUploads([]) }
      await refresh(id)
    } catch { setError(t('Sending could not be confirmed. Check the conversation before sending again.')) } finally { setSending(false) }
  }
  function selectFiles(incoming: File[]) {
    if (!incoming.length || sending) return
    const result = addMessageFiles(uploads, incoming)
    setUploads(result.files)
    setError(result.issues.map(issue => { let message = t(issue.message); for (const [key,value] of Object.entries(issue.values ?? {})) message = message.replace('{'+key+'}', String(value)); return message }).join(' '))
  }
  async function resetContext() {
    if (setup?.kind !== 'bot') return
    setSaving(true); setError('')
    try { await request(teamPath(teamId) + '/conversations/' + conversationId + '/bots/' + setup.bot.id + '/reset', { method: 'POST' }); setSetup(undefined); await refresh(teamId) }
    catch { setError(t('Could not start a new execution context.')) } finally { setSaving(false) }
  }
  async function action(run: Pick<Run, 'id'>, operation: 'cancel' | 'retry') {
    setError('')
    try { await request(teamPath(teamId) + '/runs/' + run.id + '/' + operation, { method: 'POST' }); await refresh(teamId) } catch { setError(t('Could not update this attempt.')) }
  }

  if(libraryOpen)return <DefinitionLibrary request={request} t={t} teams={teams} engines={engines} initialTeamId={teamId} onOpenTeam={id=>{setLibraryOpen(false);if(current.current.teamId===id){void refresh(id);const group=view?.conversations.find(row=>row.kind==='group');if(group)selectConversation(group.id)}else selectTeam(id)}} onBack={()=>setLibraryOpen(false)}/>

  return <section className={'teams-workspace' + (mobileChat ? ' teams-chat-open' : '') + (conversation?.kind === 'group' && flowMode !== 'closed' ? ' teams-with-flow' : '')} aria-label={t('Teams')}>
    <aside className="teams-sidebar">
      <header><h1>{t('Teams')}</h1><TeamActions active={visible} t={t} onDefinitions={() => setLibraryOpen(true)} onCreate={() => { setSetup({kind:'create'}); setError('') }}/></header>
      {teams.length > 0 && <label className="teams-picker"><span className="sr-only">{t('Choose team')}</span><select value={teamId} onChange={event => selectTeam(event.target.value)}>{teams.map(row => <option key={row.id} value={row.id}>{row.name}</option>)}</select><ChevronDown size={15} /></label>}
      {loading && <p className="teams-muted">{t('Loading…')}</p>}
      {!loading && !teams.length && <div className="teams-empty"><Users size={30} /><h2>{t('Your first team')}</h2><p>{t('Create a team, add Bots and give each one an identity.')}</p><button type="button" onClick={() => setSetup({kind:'create'})}>{t('Create team')}</button></div>}
      {view && <><button type="button" className="team-library-entry" onClick={()=>setSetup({kind:'team',team:view.team})}><Settings2 size={16}/>{t('Manage team')}</button><div className="teams-conversations">{view.conversations.filter(row => row.kind === 'group').map(row => <button key={row.id} className={conversationId === row.id ? 'selected' : ''} onClick={() => selectConversation(row.id)}><Users size={18} /><span>{t('Team group')}<small>{view.bots.filter(bot => bot.active).length} {t('members')}</small></span></button>)}
        <div className="teams-section-label"><button type="button" className="teams-section-toggle" aria-label={t('Members')} aria-expanded={membersOpen} aria-controls={membersListId} onClick={() => setMembersOpen(open => !open)}><ChevronDown size={13} style={{transform: membersOpen ? undefined : 'rotate(-90deg)'}} />{t('Members')}</button><button type="button" className="teams-section-action" aria-label={t('Add member')} onClick={() => { setError(''); setSetup({kind:'add',team:view!.team}) }}><Plus size={13} />{t('Add member')}</button></div>
        <div id={membersListId} hidden={!membersOpen}>{view.bots.filter(bot => bot.active).map(bot => <div className="teams-member team-member-definition" key={bot.id}><button type="button" aria-label={t('Edit Bot') + ': ' + bot.name} onClick={() => { setError(''); setSetup({kind:'bot',team:view!.team,bot}) }}><BotAvatar avatarId={bot.avatarId}/><span>{bot.name}<small>{bot.title}</small></span><Edit3 size={14} /></button></div>)}
        {!view.bots.length && <p className="teams-muted">{t('Add a member to your team.')}</p>}</div>
        <div className="teams-section-label"><span>{t('Private chats')}</span><button type="button" className="icon-button" aria-label={t('New private chat')} title={t('New private chat')} onClick={() => { setError(''); setChoosingPrivate(true) }}><Plus size={16} /></button></div>
        {view.conversations.filter(row => row.kind === 'direct').map(row => { const member = view.bots.find(bot => bot.id === row.botId); return member && <div className="teams-member teams-private-conversation" key={row.id}><button className={conversationId === row.id ? 'selected' : ''} onClick={() => selectConversation(row.id)}><MessageCircle size={18} /><span>{member.name}<small>{member.title}</small></span></button></div> })}
        {!view.conversations.some(row => row.kind === 'direct') && <p className="teams-muted">{t('Choose a member to start a private chat.')}</p>}
      </div></>}

      <SidebarResizeHandle active={visible} label={t('Resize team sidebar')} preferenceKey="go-bot.team-sidebar-width" rootSelector=".teams-workspace" property="--team-sidebar-width" maximumWidth={sidebarMaximum} />
    </aside>
    <div className="teams-chat">
      <header className="teams-chat-header"><button className="icon-button teams-back" aria-label={t('Back to team')} onClick={() => setMobileChat(false)}><ArrowLeft size={18} /></button><div><h2>{conversation?.kind === 'group' ? view?.team.name : bot?.name ?? t('Teams')}</h2><p>{conversation?.kind === 'group' ? t('One shared conversation for the team') : bot?.title || t('Choose a conversation')}</p></div>{conversation?.kind === 'group' && <button type="button" className="icon-button team-flow-toggle" aria-label={t('Show collaboration')} title={t('Collaboration flow')} onClick={() => setFlowMode(old => old === 'open' || old === 'auto' && window.matchMedia('(min-width: 1280px)').matches ? 'closed' : 'open')}><Network size={18} /></button>}{bot && <button className="icon-button" aria-label={t('Edit Bot')} onClick={() => setSetup({kind:'bot',team:view!.team,bot})}><Edit3 size={17} /></button>}</header>
      <div className="teams-messages" data-conversation-id={conversationId} ref={scroll} onScroll={event=>{const el=event.currentTarget;if(visibleRef.current&&el.clientHeight)scrollPosition.current={top:el.scrollTop,pinned:el.scrollHeight-el.scrollTop-el.clientHeight<64}}} aria-live="polite">
        {before && <button className="teams-older" onClick={() => void refreshMessages(teamId, conversationId, before).catch(() => setError(t('Could not load messages.')))}>{t('Load earlier messages')}</button>}
        {!messages.length && conversation && <div className="teams-chat-empty"><MessageCircle size={30} /><h3>{conversation.kind === 'group' ? t('Start the team conversation') : t('Chat privately with this Bot')}</h3><p>{conversation.kind === 'group' ? t('Send a message to start the conversation.') : t('This conversation has its own execution context.')}</p></div>}
        {groupTimeline(messages,presentations,conversation?.kind==='direct'&&bot?{kind:'bot',id:bot.id,name:bot.name}:undefined).map(row => <article key={row.id} className={'team-message team-message-' + row.sender.kind}>{row.sender.kind !== 'user' && <BotAvatar avatarId={view?.bots.find(b=>b.id===row.sender.id)?.avatarId}/>}<div className="team-message-body"><div className="team-message-heading">{row.sender.kind !== 'user' && <strong>{row.sender.kind === 'coordinator' ? t('Coordinator') : row.sender.name}{row.sender.title && <small>{row.sender.title}</small>}</strong>}<time dateTime={row.at}>{new Date(row.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</time>{conversation?.kind === 'group' && row.targets.length > 0 && <span>{row.targets.map(id => '@' + (view?.bots.find(bot => bot.id === id)?.name ?? '')).join(' ')}</span>}</div><div className={row.presentation ? 'team-presentation-content' : 'team-message-bubble'}>{'presentation' in row && row.presentation ? renderPresentation({message:{...row.presentation.event.data.message,role:'assistant'},userId,sessionId:row.presentation.sessionId,fileBase:teamPath(teamId)+('/conversations/'+conversationId)+'/sessions/'+row.presentation.sessionId}) : view?.questions?.find(q => q.publicMessageId === row.id) ? <TeamQuestionForm question={view.questions.find(q => q.publicMessageId === row.id)!} t={t} onAnswer={text => answerQuestion(view.questions.find(q => q.publicMessageId === row.id)!.id, text)} onCancel={() => cancelQuestion(view.questions.find(q => q.publicMessageId === row.id)!.id)} /> : row.content.map((block, index) => block.type === 'text' ? <div key={index} className="team-message-text">{renderMarkdown(block.text ?? '')}</div> : block.resource ? renderAttachment({file:{source:'attachment',attachmentId:block.resource.handle},kind:block.type,name:block.resource.name,userId,sessionId:'upload',fileBase:'/v1'}) : null)}</div></div></article>)}
        {conversation?.kind === 'direct' && active.filter(row => row.status !== 'unknown').map(run => <article key={run.id} className="team-message team-live-message team-run"><BotAvatar /><div className="team-message-body"><div className="team-run-heading"><strong>{(run.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === run.botId)?.name)}</strong>{run.status !== 'blocked' && <LoaderCircle size={14} className="teams-spinner" />}<span>{t(runLabels[run.status] ?? run.status)}</span><button className="icon-button" aria-label={t('Cancel attempt')} disabled={run.cancelRequested} onClick={() => void action(run, 'cancel')}><X size={15} /></button></div><div className="team-message-bubble team-run-bubble">{!live[run.id]?.text && !run.failure && !run.error && <small>{t(runLabels[run.status] ?? run.status)}</small>}{live[run.id]?.reasoning && <details><summary>{t('Thinking')}</summary><pre>{live[run.id].reasoning}</pre></details>}{live[run.id]?.tool && <small>{live[run.id].tool}</small>}{live[run.id]?.text && renderMarkdown(live[run.id].text)}{interactions[run.id]?.map(item => <InteractionForm key={item.id} item={item} t={t} onAnswer={answers => answerInteraction(run, item, answers)} />)}</div></div></article>)}
      </div>
      {conversation?.kind === 'group' && <div className="team-conversation-notices">
        {active.filter(run => run.status === 'waiting_input').flatMap(run => (interactions[run.id] ?? []).map(item => <section key={run.id + ':' + item.id} className="team-group-interaction"><strong>{run.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === run.botId)?.name}</strong><InteractionForm item={item} t={t} onAnswer={answers => answerInteraction(run, item, answers)} /></section>))}
      </div>}
      {executionNotice && <div className="team-group-feedback" role="alert"><strong>{executionNotice.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === executionNotice.botId)?.name}</strong><span>{t(executionNotice.failure?.message || runLabels[executionNotice.status ?? ''] || executionNotice.status || '')}</span>{executionNotice.runId && ['failed', 'unknown'].includes(executionNotice.status ?? '') && <button type="button" onClick={() => void action({ id: executionNotice.runId! }, 'retry')}><RotateCcw size={13} />{t('Run again')}</button>}</div>}
      {error && <div className="teams-error" role="alert">{error}<button className="icon-button" aria-label={t('Dismiss')} onClick={() => setError('')}><X size={14} /></button></div>}
      {conversation && <form className="teams-composer" onSubmit={send} onPaste={event => {
        const incoming = clipboardMessageFiles(event.clipboardData)
        if (!incoming.length) return
        event.preventDefault()
        selectFiles(incoming)
      }}>{uploads.length > 0 && <div className="teams-uploaded">{uploads.map((row,index) => <span key={index}>{row.name}<button type="button" aria-label={t('Remove attachment')} onClick={() => setUploads(old => old.filter((_,i) => i !== index))}><X size={12} /></button></span>)}</div>}<MentionInput draft={draftState} onChange={setDraftState} members={view?.bots ?? []} group={conversation.kind === 'group'} t={t} /><div className="teams-composer-actions"><input ref={fileInput} type="file" multiple hidden onChange={event => { selectFiles(Array.from(event.target.files ?? [])); event.target.value = '' }} /><button className="icon-button" type="button" disabled={sending} aria-label={t('Attach file')} onClick={() => fileInput.current?.click()}><Paperclip size={17} /></button>{conversation.kind === 'group' && recipients.length > 0 && <span className="team-mention-summary" aria-live="polite">{t('Responding') + ': ' + recipients.map(id => '@' + view?.bots.find(bot => bot.id === id)?.name).join(' ')}</span>}<button className="teams-send" type="submit" disabled={sending || (!draft.trim() && !uploads.length) || view?.team.archived} aria-label={t('Send message')}>{sending ? <LoaderCircle className="teams-spinner" size={17} /> : <Send size={17} />}</button></div></form>}
    </div>
    {conversation?.kind === 'group' && view && flowMode !== 'closed' && <><button type="button" className={'team-flow-scrim' + (flowMode === 'open' ? ' is-open' : '')} aria-label={t('Hide collaboration')} onClick={() => setFlowMode('closed')} /><TeamFlow key={teamId + ':' + conversationId} bots={(conversation.botIds ?? []).map(id => view.bots.find(bot => bot.id === id)).filter((row): row is Bot => !!row)} runs={runs} flow={(view.flow ?? []).filter(row => row.conversationId === conversationId)} mode={flowMode} t={t} onClose={() => setFlowMode('closed')} /></>}
    {setup && <TeamSetup key={setup.kind+(setup.kind==='bot'?setup.bot.id:'')} mode={setup} request={request} engines={engines} t={t} onClose={()=>setSetup(undefined)} onSaved={id=>{setSetup(undefined);if(id!==undefined){selectTeam(id);void request<{teams:Team[]}>('/v1/teams').then(result=>setTeams(availableTeams(result.teams)))}else{void refresh(teamId);void request<{teams:Team[]}>('/v1/teams').then(result=>setTeams(availableTeams(result.teams)))}}} extra={setup.kind==='bot'&&view?.bindings.some(row=>row.botId===setup.bot.id&&row.conversationId===conversationId)&&<button type="button" disabled={saving||view.bindings.some(row=>row.botId===setup.bot.id&&row.conversationId===conversationId&&!row.resetAllowed)} onClick={()=>void resetContext()}>{t('New execution context')}</button>}/>}
    {choosingPrivate && <TeamModal title={t('New private chat')} close={()=>setChoosingPrivate(false)} busy={saving}><div className="teams-private-picker"><p>{t('Choose a member to start a private chat.')}</p>{view?.bots.filter(bot=>bot.active).map(bot=><button type="button" key={bot.id} disabled={saving} aria-label={t('Start private chat')+': '+bot.name} onClick={()=>void newPrivateChat(bot.id)}><BotAvatar avatarId={bot.avatarId}/><span><strong>{bot.name}</strong><small>{bot.title}</small></span><MessageCircle size={17}/></button>)}{error&&<p role="alert">{error}</p>}</div></TeamModal>}


  </section>
}

function BotAvatar({avatarId}:{avatarId?:string}={}) {
  return <span className="team-bot-avatar" aria-hidden="true"><CompanionImage id={companionId(avatarId)} /></span>
}

function InteractionForm({ item, t, onAnswer }: { item: Interaction; t: Props['t']; onAnswer: (answers: Record<string, string[]>) => Promise<void> }) {
  const [answers, setAnswers] = useState<Record<string, string[]>>({}), [busy, setBusy] = useState(false), [error, setError] = useState(false)
  return <form className="team-interaction" onSubmit={event => { event.preventDefault(); setBusy(true); setError(false); void onAnswer(answers).catch(() => setError(true)).finally(() => setBusy(false)) }}><h4>{item.title}</h4>{item.detail && <p>{item.detail}</p>}{item.questions.map(q => <fieldset key={q.id}><legend>{q.text}</legend>{q.options?.map(option => <label key={option.label}><input type={q.multiple ? 'checkbox' : 'radio'} name={item.id + q.id} checked={answers[q.id]?.includes(option.label) ?? false} onChange={event => setAnswers(old => ({ ...old, [q.id]: q.multiple ? event.target.checked ? [...(old[q.id] ?? []), option.label] : (old[q.id] ?? []).filter(value => value !== option.label) : [option.label] }))} />{option.label}</label>)}<input aria-label={q.text} placeholder={t('Your answer')} value={(answers[q.id] ?? []).filter(value => !q.options?.some(option => option.label === value)).join('\n')} onChange={event => setAnswers(old => ({ ...old, [q.id]: [...(old[q.id] ?? []).filter(value => q.options?.some(option => option.label === value)), ...(event.target.value ? [event.target.value] : [])] }))} /></fieldset>)}{error && <p role="alert">{t('Could not send the answer.')}</p>}<button disabled={busy}>{t('Submit answer')}</button></form>
}

function TeamQuestionForm({ question: q, t, onAnswer, onCancel }: { question: TeamQuestion; t: (s: string) => string; onAnswer: (text: string) => Promise<void>; onCancel: () => Promise<void> }) {
  const [text, setText] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState(false)
  return <form className="team-interaction" onSubmit={event => { event.preventDefault(); if (!text.trim()) return; setBusy(true); setError(false); void onAnswer(text).catch(() => setError(true)).finally(() => setBusy(false)) }}><p>{q.text}</p>{q.state === 'pending' ? <>{q.options?.length ? <select aria-label={q.text} value={text} onChange={e => setText(e.target.value)}><option value="">{t('Choose an answer')}</option>{q.options.map(o => <option key={o}>{o}</option>)}</select> : <input aria-label={q.text} value={text} placeholder={t('Your answer')} onChange={e => setText(e.target.value)} />}<button disabled={busy || !text.trim()}>{t('Submit answer')}</button><button type="button" disabled={busy} onClick={() => { setBusy(true); setError(false); void onCancel().catch(() => setError(true)).finally(() => setBusy(false)) }}>{t('Cancel question')}</button>{error && <p role="alert">{t('Could not send the answer.')}</p>}</> : <p>{q.state === 'answered' ? q.answer : t('Cancelled')}</p>}</form>
}
