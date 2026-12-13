import { MobileTeamSetup, type MobileSetupMode } from './TeamDefinitions'
import { TeamFlowSheet } from './TeamFlow'
import {MessageView} from './Message'
import {Images,FileTile,type Preview} from './MessageMedia'
import {ImageViewer} from './ImageViewer'
import {groupTimeline,type Presentation} from '../../frontend/src/team/presentations'
import { CompanionImage } from './Companion'
import { companionId } from '../../frontend/src/companions/catalog'
import * as DocumentPicker from 'expo-document-picker'
import { File } from 'expo-file-system'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ComponentRef } from 'react'
import { ActivityIndicator, BackHandler, Keyboard, Pressable, ScrollView, StyleSheet, Text, TextInput, useWindowDimensions, View } from 'react-native'
import { ArrowLeft, Bot as BotIcon, Edit3, Plus, Paperclip, Send, Users, X, Network, Settings2, MoreHorizontal, MessageCircle, ChevronRight, UserRound, Sparkles } from 'lucide-react-native'
import type { Controller } from './api'
import { MarkdownText } from './MarkdownText'
import { Button, Field, Hint, IconButton, Sheet, SheetScroll, ink, muted, line } from './ui'
import { useLocale } from './locale'
import { changeMentionText, emptyMentionDraft, insertMention, mentionOptions, mentionQuery, mentionTargets, type MentionDraft, type MentionOption } from '../../frontend/src/team/mentions'
import { type Bot, type Engine, type Interaction, type Message, type Run, type Team, type TeamEvent, type TeamWatch, type TeamView, type TeamQuestion, loadMessagePage, mergeMessages, runLabels, teamPath, terminal, write } from '../../frontend/src/team/types'

export function Teams({ selection, onSelectTeam: setTeamId, api, watch, active, bottomInset, topInset, onExit }: { selection:{id:string}; onSelectTeam:(id:string)=>void; api: Controller; watch: TeamWatch; active: boolean; bottomInset: number; topInset: number; onExit: () => void }) {
  const { t } = useLocale(), viewport = useWindowDimensions()
  const teamId=selection.id
  const request=useCallback(<T,>(path:string,options?:RequestInit)=>api.request<T>(path,options),[api])
  const [flowOpen, setFlowOpen] = useState(false), [actionsOpen,setActionsOpen] = useState(false), [headerBottom,setHeaderBottom] = useState(topInset+58)
  useEffect(() => { if (!active) setActionsOpen(false) }, [active])
  const [view, setView] = useState<TeamView>()
  const [cid, setCid] = useState(''), [messages, setMessages] = useState<Message[]>([]), [before, setBefore] = useState('')
  useEffect(() => { setFlowOpen(false) }, [teamId, cid])
  const [presentations,setPresentations]=useState<Presentation[]>([]),[preview,setPreview]=useState<Preview>()
  const [engines, setEngines] = useState<Engine[]>([]), [setup, setSetup] = useState<MobileSetupMode>()
  const [caretSelection, setSelection] = useState({ start: 0, end: 0 }), [inputFocused, setInputFocused] = useState(false)
  const [uploads, setUploads] = useState<DocumentPicker.DocumentPickerAsset[]>([])
  const [draftState, setDraftState] = useState<MentionDraft>(emptyMentionDraft), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const [live, setLive] = useState<Record<string, string>>({}), [interactions, setInteractions] = useState<Record<string, Interaction[]>>({})
  const [panel,setPanel]=useState<'members'|'chats'>()
  const [memberMenu,setMemberMenu]=useState<{id:string;x:number;y:number}>(), [profileId,setProfileId]=useState('')
  const menuMember=view?.bots.find(row=>row.id===memberMenu?.id), profile=view?.bots.find(row=>row.id===profileId)
  const members=view?.bots.filter(row=>row.active) ?? []
  const group=view?.conversations.find(row=>row.kind==='group')
  useEffect(() => { setActionsOpen(false); setMemberMenu(undefined); setPanel(undefined); setProfileId(''); if(view?.team.id===selection.id && group && current.current.cid!==group.id) selectConversation(group.id) }, [selection])
  const draft = draftState.text
  const input = useRef<ComponentRef<typeof TextInput>>(null)
  const pendingCaret = useRef<number | undefined>(undefined)
  useLayoutEffect(() => {
    const caret = pendingCaret.current
    if (caret === undefined) return
    pendingCaret.current = undefined
    input.current?.focus(); input.current?.setNativeProps({ selection: { start: caret, end: caret } })
  }, [draftState])
  const messageRows = useRef(messages); messageRows.current = messages
  const current = useRef({ teamId, cid,kind:undefined as 'group'|'direct'|undefined }); current.current = { teamId, cid,kind:view?.conversations.find(row=>row.id===cid)?.kind }
  const scroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const scrollPosition=useRef({top:0,pinned:true}), restoringPosition=useRef(false), activeRef=useRef(active);activeRef.current=active
  useLayoutEffect(()=>{
    if(!active)return
    const saved={...scrollPosition.current};restoringPosition.current=true
    let completed:number|undefined
    const frame=requestAnimationFrame(()=>{if(saved.pinned)scroll.current?.scrollToEnd({animated:false});else scroll.current?.scrollTo({y:saved.top,animated:false});completed=requestAnimationFrame(()=>{restoringPosition.current=false})})
    return()=>{cancelAnimationFrame(frame);if(completed!==undefined)cancelAnimationFrame(completed);restoringPosition.current=false}
  },[active,cid])
  const conversation = view?.conversations.find(row => row.id === cid), bot = view?.bots.find(row => row.id === conversation?.botId)
  const recipients = conversation?.kind === 'group' ? mentionTargets(draftState, view?.bots ?? []) : []
  const query = conversation?.kind === 'group' && inputFocused ? mentionQuery(draftState, caretSelection) : undefined
  const options = query ? mentionOptions(view?.bots ?? [], query.query) : []
  const runs = view?.runs.filter(row => row.conversationId === cid && !row.supersededBy) ?? []
  const [executionNotice, setExecutionNotice] = useState<TeamEvent>()
  useEffect(() => { if (!executionNotice) return; const timer = setTimeout(() => setExecutionNotice(undefined), 3000); return () => clearTimeout(timer) }, [executionNotice])
  useEffect(() => { if (!error) return; const timer = setTimeout(() => setError(''), 3000); return () => clearTimeout(timer) }, [error])
  useEffect(() => { setExecutionNotice(undefined) }, [teamId, cid])
  const refresh = useCallback(async (id: string) => { const next = await api.request<TeamView>(teamPath(id)); if (current.current.teamId === id) { setView(next); const pending = new Set(next.runs.filter(row => !terminal(row)).map(row => row.id)); setLive(old => Object.fromEntries(Object.entries(old).filter(([key]) => pending.has(key)))) } }, [api])
  const refreshPresentations = useCallback(async (id: string) => {
    const cid=current.current.cid;if(!cid)return
    const result = await api.request<{ presentations: Presentation[] }>(teamPath(id) + '/conversations/'+cid+'/presentations')
    if (current.current.teamId === id&&current.current.cid===cid) setPresentations(result.presentations)
  }, [api])
  const readMessages = useCallback(async (id: string, conversation: string, older = '', initial = false) => {
    const page = await loadMessagePage((path, options) => api.request(path, options), teamPath(id) + '/conversations/' + conversation + '/messages', initial ? [] : messageRows.current, older)
    if (current.current.teamId !== id || current.current.cid !== conversation) return
    setMessages(old => mergeMessages(old, page.messages)); if (older || initial) setBefore(page.before)
  }, [api])
  useEffect(() => { if(!active)return;let disposed=false;void api.request<{engines:Engine[]}>('/v1/teams/engines').then(result=>{if(!disposed)setEngines(result.engines)}).catch(()=>{if(!disposed)setError(t('Could not load teams.'))});return()=>{disposed=true} },[api,active,t])
  useEffect(()=>{const abort=new AbortController();void watch('',abort.signal,event=>{if(event.type==='deleted'&&event.teamId===current.current.teamId)setTeamId('')});return()=>abort.abort()},[watch,setTeamId])
  useEffect(() => {
    setView(undefined); setPresentations([]); setPreview(undefined); setSetup(undefined); setPanel(undefined); setMemberMenu(undefined); setProfileId(''); setCid(''); setMessages([]); setLive({}); setDraft(''); setUploads([])
    scrollPosition.current={top:0,pinned:true}
  },[teamId])
  useEffect(() => {
    if (view?.team.id !== teamId) return
    const group = view?.conversations.find(row => row.kind === 'group')
    if (group) setCid(group.id)
  }, [view?.team.id, teamId])
  useEffect(()=>{
    if (!active || !teamId) return
    void refresh(teamId).catch(() => setError(t('Could not load this team.')))
  }, [active, teamId, refresh, t])
  useEffect(() => {
    if (!active || !teamId) return
    const abort = new AbortController(); let timer: ReturnType<typeof setTimeout> | undefined
    const update = () => { if (timer || abort.signal.aborted) return; timer = setTimeout(() => { timer = undefined; void refresh(teamId).then(() => { const id = current.current.cid; if (id) return readMessages(teamId, id) }).catch(() => {}) }, 150) }
    const receive = (event: TeamEvent) => { if (abort.signal.aborted) return; if(event.type==='deleted')return;if(event.type==='execution.notice'){if(event.conversationId===current.current.cid)setExecutionNotice(event);return};if(event.type==='presentation'&&!event.teamId&&current.current.kind!=='direct')return;if(event.type==='presentation'||event.type==='resync'){void refreshPresentations(teamId).catch(()=>setError(t('File unavailable.')));if(event.type==='presentation')return}; if (event.type !== 'live') { if (event.type === 'resync') setLive({}); update(); return }; if (event.runId && event.live?.type === 'text.delta') { const id = event.runId, text = event.live.text ?? ''; setLive(old => ({ ...old, [id]: ((old[id] ?? '') + text).slice(-100_000) })) } }
    void watch(teamId, abort.signal, receive)

    return () => { abort.abort(); clearTimeout(timer) }
  }, [api, watch, active, teamId, refresh, refreshPresentations, readMessages, t])
  useEffect(() => { setMessages([]); setBefore(''); setUploads([]); setError(''); setInteractions({}); if (teamId && cid) void readMessages(teamId, cid, '', true).catch(() => setError(t('Could not load messages.'))) }, [teamId, cid, readMessages, t])
  useEffect(()=>{setPresentations([]);if(teamId&&cid)void refreshPresentations(teamId).catch(()=>setError(t('File unavailable.')))},[teamId,cid,refreshPresentations,t])
  const waiting = runs.filter(row => row.status === 'waiting_input').map(row => row.id).join(',')
  useEffect(() => { if (!active || !waiting) return; const abort = new AbortController(); for (const id of waiting.split(',')) void api.request<{ interactions: Interaction[] }>(teamPath(teamId) + '/runs/' + id + '/interactions', { signal: abort.signal }).then(result => { if (!abort.signal.aborted) setInteractions(old => ({ ...old, [id]: result.interactions })) }).catch(() => {}); return () => abort.abort() }, [api, active, teamId, waiting])
  useEffect(() => { if (!active) return; const listener = BackHandler.addEventListener('hardwareBackPress', () => { if (memberMenu) { setMemberMenu(undefined); return true }; if (actionsOpen) { setActionsOpen(false); return true }; if (Keyboard.isVisible()) { Keyboard.dismiss(); return true }; back(); return true }); return () => listener.remove() }, [active, cid, teamId, onExit, actionsOpen, memberMenu])
  function setDraft(text: string) { setDraftState(old => changeMentionText(old, text, caretSelection)); if (!text) setSelection({ start: 0, end: 0 }) }
  function selectConversation(id: string) { scrollPosition.current={top:0,pinned:true};current.current = { teamId, cid: id,kind:view?.conversations.find(row=>row.id===id)?.kind }; setMessages([]); setBefore(''); setDraft(''); setUploads([]); setInteractions({}); setCid(id) }
  function back() { if (conversation?.kind==='direct' && group) selectConversation(group.id); else if (teamId) setTeamId(''); else onExit() }
  function openMember(id:string,point:{x:number;y:number}) { Keyboard.dismiss(); setInputFocused(false); setActionsOpen(false); setMemberMenu({id,...point}) }
  function openPanel(next:'members'|'chats') { Keyboard.dismiss(); setInputFocused(false); setActionsOpen(false); setPanel(next) }
  function privateChat(member:Bot) { const existing=view?.conversations.find(row=>row.kind==='direct'&&row.botId===member.id); if(existing)selectConversation(existing.id);else void newPrivateChat(member.id) }
  async function newPrivateChat(botId: string) { if (busy) return; const id=teamId; setBusy(true); setError(''); try { const chat = await api.request<{ id: string }>(teamPath(id) + '/conversations', write('POST', { botId })); await refresh(id); if(current.current.teamId===id)selectConversation(chat.id) } catch { if(current.current.teamId===id)setError(t('Could not create private chat.')) } finally { setBusy(false) } }
  async function send() {
    if ((!draft.trim() && !uploads.length) || !conversation || busy) return
    const id = teamId, conversationId = cid; setBusy(true); setError('')
    const targets = conversation.kind === 'direct' ? [] : recipients
    function messageRequest(): RequestInit {
      const content = draft.trim() ? [{type:'text',text:draft}] : []
      if (!uploads.length) return write('POST', {content,targets})
      const body = new FormData(); body.append('content', JSON.stringify({content,targets}))
      for (const picked of uploads) body.append(['image/png','image/jpeg','image/webp','image/gif'].includes(picked.mimeType ?? '') ? 'images' : 'files', new File(picked.uri), picked.name)
      return {method:'POST',body}
    }
    try { const result = await api.request<{ message: Message }>(teamPath(id) + '/conversations/' + conversationId + '/messages', messageRequest()); if (current.current.teamId === id && current.current.cid === conversationId) { setMessages(old => mergeMessages(old, [result.message])); setDraft(''); setUploads([]) }; await refresh(id) } catch { setError(t('Sending could not be confirmed. Check the conversation before sending again.')) } finally { setBusy(false) }
  }
  async function answerInteraction(run: Run, item: Interaction, answers: Record<string, string[]>) {
    await api.request(teamPath(teamId) + '/runs/' + run.id + '/interactions', write('POST', { id: item.id, answers }))
    setInteractions(old => ({ ...old, [run.id]: old[run.id]?.filter(row => row.id !== item.id) ?? [] }))
    await refresh(teamId)
  }
  async function runAction(run: Pick<Run, 'id'>, action: 'cancel' | 'retry') { try { await api.request(teamPath(teamId) + '/runs/' + run.id + '/' + action, { method: 'POST' }); await refresh(teamId) } catch { setError(t('Could not update this attempt.')) } }
  async function selectFiles() {
    const id = teamId, conversationId = cid
    try {
      const result = await DocumentPicker.getDocumentAsync({ copyToCacheDirectory: true, multiple: true })
      if (result.canceled || current.current.teamId !== id || current.current.cid !== conversationId) return
      const files = [...uploads, ...result.assets], image = (file: DocumentPicker.DocumentPickerAsset) => ['image/png','image/jpeg','image/webp','image/gif'].includes(file.mimeType ?? '')
      if (files.some(file => (file.size ?? new File(file.uri).size) > (image(file) ? 50 : 32) * 1024 ** 2)) throw new Error(t('An attachment exceeds its size limit.'))
      if (files.filter(image).length > 20 || files.filter(file => !image(file)).length > 8 || files.reduce((sum,file) => sum+(file.size ?? new File(file.uri).size),0) > 200 * 1024 ** 2) throw new Error(t('Attachments exceed the message limit.'))
      setUploads(files); setError('')
    } catch (error) { setError(error instanceof Error ? error.message : t('Could not open the attachment.')) }
  }
  async function resetContext() {
    if (setup?.kind!=='bot') return
    setBusy(true); setError('')
    try { await api.request(teamPath(teamId) + '/conversations/' + cid + '/bots/' + setup.bot.id + '/reset', { method: 'POST' }); setSetup(undefined); await refresh(teamId) }
    catch { setError(t('Could not start a new execution context.')) } finally { setBusy(false) }
  }
  function chooseMention(option: MentionOption) {
    if (!query) return
    const next = insertMention(draftState, query, option)
    pendingCaret.current = next.caret
    setDraftState(next.draft); setSelection({ start: next.caret, end: next.caret })
  }
  return <View style={styles.root}>
    <View onLayout={event => setHeaderBottom(event.nativeEvent.layout.height)} style={[styles.header,{paddingTop:topInset+8,paddingLeft:68}]}>
      {conversation?.kind!=='group' && <IconButton label={t('Back')} onPress={back}><ArrowLeft size={21} color={ink}/></IconButton>}
      <Pressable accessibilityRole="button" accessibilityLabel={t(conversation?.kind==='direct'?'Member profile':'View members')} disabled={!view} style={styles.headerTitle} onPress={event=>bot?openMember(bot.id,{x:event.nativeEvent.pageX,y:event.nativeEvent.pageY}):openPanel('members')}>
        <Text style={styles.heading} numberOfLines={1}>{bot?.name ?? view?.team.name ?? t('Teams')}</Text>
        {view && <Text style={styles.caption} numberOfLines={1}>{bot?.title || `${members.length} ${t('members')}`} {conversation?.kind==='group'?'⌄':''}</Text>}
      </Pressable>
      {conversation?.kind==='group' && <IconButton label={t('Show collaboration')} onPress={()=>{Keyboard.dismiss();setInputFocused(false);setFlowOpen(true)}}><Network size={19} color={ink}/></IconButton>}
      <IconButton label={t('Team menu')} disabled={!view} onPress={()=>{Keyboard.dismiss();setMemberMenu(undefined);setActionsOpen(!actionsOpen)}}><MoreHorizontal size={22} color={ink}/></IconButton>
    </View>
    {!cid ? <View style={styles.empty}><ActivityIndicator/></View> : <><ScrollView ref={scroll} contentContainerStyle={styles.messageList} keyboardShouldPersistTaps="handled" scrollEventThrottle={120} onScroll={event=>{const e=event.nativeEvent;if(activeRef.current&&!restoringPosition.current&&e.layoutMeasurement.height>0)scrollPosition.current={top:e.contentOffset.y,pinned:e.contentSize.height-e.contentOffset.y-e.layoutMeasurement.height<64}}} onContentSizeChange={()=>{if(activeRef.current&&scrollPosition.current.pinned)scroll.current?.scrollToEnd({animated:false})}}>
      {before && <Button label={t('Load earlier messages')} onPress={() => void readMessages(teamId, cid, before).catch(() => setError(t('Could not load messages.')))} />}
      {!messages.length && <Text style={styles.caption}>{t(conversation?.kind === 'group' ? 'Start the team conversation' : 'Chat privately with this Bot')}</Text>}
      {groupTimeline(messages,presentations,conversation?.kind==='direct'&&bot?{kind:'bot',id:bot.id,name:bot.name}:undefined).map(row => <View key={row.id} style={[styles.messageRow, row.sender.kind === 'user' && styles.userRow]}>{row.sender.kind !== 'user' && (row.sender.kind==='bot' && view?.bots.some(b=>b.id===row.sender.id) ? <Pressable accessibilityRole="button" accessibilityLabel={t('Member actions')+': '+(view.bots.find(b=>b.id===row.sender.id)?.name ?? row.sender.name)} hitSlop={6} onPress={event=>openMember(row.sender.id,{x:event.nativeEvent.pageX,y:event.nativeEvent.pageY})}><BotAvatar avatarId={view.bots.find(b=>b.id===row.sender.id)?.avatarId}/></Pressable> : <View style={styles.coordinatorAvatar}><Sparkles size={19} color="#8973bd"/></View>)}<View style={[styles.messageBody, row.sender.kind === 'user' && styles.userBody]}>{row.sender.kind !== 'user' && <Text style={styles.author}>{row.sender.kind === 'coordinator' ? t('Coordinator') : row.sender.name}{row.sender.title ? ' · '+row.sender.title : ''}</Text>}<View style={row.presentation ? { paddingVertical: 4, alignSelf: 'stretch' } : [styles.message, row.sender.kind === 'user' ? styles.user : styles.bot]}>{row.presentation ? <MessageView api={api} id={row.presentation.sessionId} fileBase={teamPath(teamId)+('/conversations/'+cid)+'/sessions/'+row.presentation.sessionId} hideIdentity message={{...row.presentation.event.data.message,role:'assistant'}} results={{}} openImage={setPreview} onOpenSpace={()=>{}}/> : view?.questions?.find(q => q.publicMessageId === row.id) ? <QuestionCard question={view.questions.find(q => q.publicMessageId === row.id)!} onAnswer={async text => { const q = view.questions.find(q => q.publicMessageId === row.id)!; await api.request(teamPath(teamId) + "/questions/" + q.id + "/answer", write("POST", { text })); await refresh(teamId) }} onCancel={async () => { const q = view.questions.find(q => q.publicMessageId === row.id)!; await api.request(teamPath(teamId) + "/questions/" + q.id + "/cancel", { method: "POST" }); await refresh(teamId) }} /> : row.content.map((block, index) => block.type === 'text' ? <MarkdownText key={index} text={block.text ?? ''} /> : block.resource ? block.type==='image'?<Images key={index} images={[{id:block.resource.handle,file:{source:'attachment',attachmentId:block.resource.handle},name:block.resource.name,mediaType:block.resource.mediaType}]} api={api} sessionId="upload" fileBase="/v1" openImage={setPreview}/>:<FileTile key={index} preview={{uri:api.fileURL('upload',{source:'attachment',attachmentId:block.resource.handle},block.resource.name,'/v1'),headers:api.headers,name:block.resource.name}}/> : null)}</View></View></View>)}
      {conversation?.kind === 'direct' && runs.filter(row => !terminal(row)).slice(-6).map(run => <View key={run.id} style={styles.messageRow}><BotAvatar /><View style={styles.messageBody}><Text style={styles.author}>{(run.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === run.botId)?.name)}</Text><View style={[styles.message, styles.bot, styles.run]}><Text style={styles.caption}>{t(runLabels[run.status] ?? run.status)}</Text>{!terminal(run) && live[run.id] && <MarkdownText text={live[run.id]} />}{['failed', 'cancelled', 'unknown'].includes(run.status) ? <><Text style={styles.caption}>{run.status === 'unknown' ? t('It may already have executed. Running again sends a new request.') : ''}</Text><Button label={t('Run again')} onPress={() => void runAction(run, 'retry')} /></> : <Button label={t('Cancel attempt')} disabled={run.cancelRequested} onPress={() => void runAction(run, 'cancel')} />}{interactions[run.id]?.map(item => <MobileInteraction key={item.id} item={item} onAnswer={answers => answerInteraction(run, item, answers)} />)}</View></View></View>)}
    </ScrollView>{conversation?.kind === 'group' && <ScrollView style={styles.notices} contentContainerStyle={styles.noticeList} keyboardShouldPersistTaps="handled">
      {runs.filter(run => run.status === 'waiting_input').flatMap(run => (interactions[run.id] ?? []).map(item => <View key={run.id + ':' + item.id}><Text style={styles.author}>{run.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === run.botId)?.name}</Text><MobileInteraction item={item} onAnswer={answers => answerInteraction(run, item, answers)} /></View>))}
    </ScrollView>}<View style={[styles.composer, { paddingBottom: bottomInset }]}>
{query && <View style={styles.mentionMenu}><Text style={styles.caption}>{t('Who should respond?')}</Text><ScrollView style={{ maxHeight: 200 }} keyboardShouldPersistTaps="always">{options.length ? options.map(option => <Pressable accessibilityRole="button" accessibilityLabel={option.name} key={option.id} style={styles.mentionOption} onPress={() => chooseMention(option)}><BotIcon size={18} color={ink} /><View style={{ flex: 1 }}><Text style={styles.mentionName}>{option.name}</Text><Text style={styles.caption} numberOfLines={1}>{option.description || t('No identity set')}</Text></View></Pressable>) : <Text style={styles.caption}>{t('No matching members')}</Text>}</ScrollView></View>}{conversation?.kind === 'group' && recipients.length > 0 && <Text style={styles.caption} numberOfLines={2}>{t('Responding') + ': ' + recipients.map(id => '@' + view?.bots.find(bot => bot.id === id)?.name).join(' ')}</Text>}{uploads.map((row,index) => <View style={styles.inputRow} key={index}><Text style={styles.caption}>{row.name}</Text><IconButton label={t('Remove attachment')} onPress={() => setUploads(old => old.filter((_,i) => i !== index))}><X size={13} color={muted} /></IconButton></View>)}<View style={styles.inputRow}><IconButton label={t('Attach file')} disabled={busy} onPress={() => void selectFiles()}><Paperclip size={20} color={ink} /></IconButton><TextInput ref={input} accessibilityLabel={t('Message')} multiline maxLength={524288} style={styles.input} value={draft} onChangeText={setDraft} onSelectionChange={event => setSelection(event.nativeEvent.selection)} onFocus={() => setInputFocused(true)} onBlur={() => setInputFocused(false)} placeholder={t(conversation?.kind === 'group' ? 'Message the team, or @ a member…' : 'Message this Bot…')} /><IconButton label={t('Send message')} disabled={busy || (!draft.trim() && !uploads.length)} onPress={() => void send()}>{busy ? <ActivityIndicator /> : <Send size={20} color={ink} />}</IconButton></View></View></>}
    {executionNotice && <View style={styles.notice}><Text style={styles.author}>{executionNotice.botId === 'coordinator' ? t('Coordinator') : view?.bots.find(bot => bot.id === executionNotice.botId)?.name}</Text><Text accessibilityRole="alert" style={styles.caption}>{t(executionNotice.failure?.message || runLabels[executionNotice.status ?? ''] || executionNotice.status || '')}</Text>{executionNotice.runId && ['failed','unknown'].includes(executionNotice.status ?? '') && <Button label={t('Run again')} onPress={() => void runAction({id:executionNotice.runId!},'retry')} />}</View>}
    {!!error && <View style={styles.error}><Text style={{ flex: 1, color: '#a54343', fontSize: 12 }}>{error}</Text><IconButton label={t('Dismiss')} onPress={() => setError('')}><X size={15} color={muted} /></IconButton></View>}
    {flowOpen && active && group && view && <TeamFlowSheet key={teamId + ':' + group.id} bots={(group.botIds ?? []).map(id => view.bots.find(bot => bot.id === id)).filter((bot): bot is Bot => !!bot)} runs={view.runs.filter(row=>row.conversationId===group.id&&!row.supersededBy)} flow={(view.flow ?? []).filter(item => item.conversationId === group.id)} onClose={() => setFlowOpen(false)} />}
    {setup&&<MobileTeamSetup key={setup.kind+(setup.kind==='bot'?setup.bot.id:'')} mode={setup} request={request} engines={engines} onClose={()=>setSetup(undefined)} onSaved={id=>{setSetup(undefined);if(id!==undefined)setTeamId(id);else void refresh(teamId)}} extra={setup.kind==='bot'&&view?.bindings.some(row=>row.botId===setup.bot.id&&row.conversationId===cid)&&<Button label={t('New execution context')} disabled={busy||view.bindings.some(row=>row.botId===setup.bot.id&&row.conversationId===cid&&!row.resetAllowed)} onPress={()=>void resetContext()}/>}/>}
    {actionsOpen && <><Pressable accessibilityRole="button" accessibilityLabel={t('Close menu')} style={[StyleSheet.absoluteFill,{zIndex:20}]} onPress={()=>setActionsOpen(false)}/><View accessibilityRole="menu" accessibilityViewIsModal style={[styles.actionsMenu,{top:headerBottom+6}]}>
      {view && <>
        <MenuItem label={t('Members')} icon={<Users size={17} color={ink}/>} onPress={()=>openPanel('members')}/>
        <MenuItem label={t('Private chats')} icon={<MessageCircle size={17} color={ink}/>} onPress={()=>openPanel('chats')}/>
        <MenuItem label={t('Show collaboration')} icon={<Network size={17} color={ink}/>} onPress={()=>{setActionsOpen(false);setFlowOpen(true)}}/>
        <MenuItem label={t('Manage team')} icon={<Settings2 size={17} color={ink}/>} onPress={()=>{setActionsOpen(false);setSetup({kind:'team',team:view.team})}}/>
      </>}
    </View></>}
    {memberMenu && menuMember && <><Pressable accessibilityRole="button" accessibilityLabel={t('Close menu')} style={[StyleSheet.absoluteFill,{zIndex:30}]} onPress={()=>setMemberMenu(undefined)}/><View accessibilityRole="menu" accessibilityLabel={t('Member actions')+': '+menuMember.name} accessibilityViewIsModal style={[styles.actionsMenu,{zIndex:31,width:218,left:Math.max(12,Math.min(viewport.width-230,memberMenu.x+12)),right:undefined,top:Math.max(headerBottom+6,Math.min(viewport.height-bottomInset-250,memberMenu.y+12))}]}>
      <View style={styles.menuIdentity}><BotAvatar avatarId={menuMember.avatarId}/><View style={{flex:1}}><Text style={styles.author} numberOfLines={1}>{menuMember.name}</Text><Text style={styles.caption} numberOfLines={1}>{menuMember.title}</Text></View></View>
      <MenuItem label={t('Private chat')} disabled={busy||!menuMember.active} icon={<MessageCircle size={17} color={ink}/>} onPress={()=>{setMemberMenu(undefined);privateChat(menuMember)}}/>
      <MenuItem label={t('Member profile')} icon={<UserRound size={17} color={ink}/>} onPress={()=>{setMemberMenu(undefined);setProfileId(menuMember.id)}}/>
      <MenuItem label={t('Edit Bot')} icon={<Edit3 size={17} color={ink}/>} onPress={()=>{setMemberMenu(undefined);setSetup({kind:'bot',team:view!.team,bot:menuMember})}}/>
    </View></>}
    {panel==='members' && view && <Sheet title={t('Members')} onClose={()=>setPanel(undefined)}>{dismiss=><SheetScroll>
      <View style={styles.sectionRow}><Text style={styles.caption}>{view.team.name} · {members.length} {t('members')}</Text><Button label={t('Add member')} onPress={()=>dismiss(()=>setSetup({kind:'add',team:view.team}))}><Plus size={16} color={ink}/></Button></View>
      <View style={styles.memberGrid}>
        <View style={styles.memberCell}><View style={[styles.coordinatorAvatar,{width:52,height:52,borderRadius:18}]}><Sparkles size={25} color="#8973bd"/></View><Text style={styles.memberName}>{t('Coordinator')}</Text></View>
        {members.map(member=><Pressable key={member.id} accessibilityRole="button" accessibilityLabel={t('Member actions')+': '+member.name} style={styles.memberCell} onPress={event=>{const point={x:event.nativeEvent.pageX,y:event.nativeEvent.pageY};dismiss(()=>openMember(member.id,point))}}><BotAvatar avatarId={member.avatarId} size={52}/><Text numberOfLines={1} style={styles.memberName}>{member.name}</Text><Text numberOfLines={2} style={[styles.caption,{textAlign:'center'}]}>{member.title}</Text></Pressable>)}
      </View>
    </SheetScroll>}</Sheet>}
    {panel==='chats' && view && <Sheet title={t('Private chats')} onClose={()=>setPanel(undefined)}>{dismiss=><SheetScroll>
      {view.conversations.filter(row=>row.kind==='direct').map(row=>{const member=view.bots.find(b=>b.id===row.botId);return member&&<Pressable key={row.id} accessibilityRole="button" accessibilityLabel={member.name} style={styles.row} onPress={()=>dismiss(()=>selectConversation(row.id))}><BotAvatar avatarId={member.avatarId}/><View style={{flex:1}}><Text style={styles.rowText}>{member.name}</Text><Text style={styles.caption}>{member.title}</Text></View><ChevronRight size={17} color={muted}/></Pressable>})}
      {!view.conversations.some(row=>row.kind==='direct')&&<Text style={styles.caption}>{t('Choose a member to start a private chat.')}</Text>}
      <Button label={t('New private chat')} onPress={()=>dismiss(()=>setPanel('members'))}><Plus size={17} color={ink}/></Button>
    </SheetScroll>}</Sheet>}
    {profile && view && <Sheet title={t('Member profile')} onClose={()=>setProfileId('')}>{dismiss=><SheetScroll>
      <View style={styles.profileHead}><BotAvatar avatarId={profile.avatarId} size={64}/><Text style={styles.heading}>{profile.name}</Text><Text style={styles.caption}>{profile.title}</Text></View>
      <Text style={styles.profileIdentity}>{profile.identity||t('No identity set')}</Text>
      <Button label={t('Private chat')} primary disabled={!profile.active} onPress={()=>dismiss(()=>privateChat(profile))}><MessageCircle size={17} color="#fff"/></Button>
      {view.conversations.some(row=>row.kind==='direct'&&row.botId===profile.id)&&<Button label={t('New private chat')} onPress={()=>dismiss(()=>void newPrivateChat(profile.id))}/>}
      <Button label={t('Edit Bot')} onPress={()=>dismiss(()=>setSetup({kind:'bot',team:view.team,bot:profile}))}/>
    </SheetScroll>}</Sheet>}


  {preview&&<ImageViewer preview={preview} close={()=>setPreview(undefined)}/>}</View>
}

function MenuItem({label,icon,onPress,disabled=false}:{label:string;icon:React.ReactNode;onPress:()=>void;disabled?:boolean}) {
  return <Pressable accessibilityRole="menuitem" accessibilityLabel={label} disabled={disabled} style={({pressed})=>[styles.actionItem,pressed&&{backgroundColor:'#f0f0f3'},disabled&&{opacity:.45}]} onPress={onPress}>{icon}<Text style={styles.actionText}>{label}</Text></Pressable>
}

function BotAvatar({avatarId,size=34}:{avatarId?:string;size?:number}={}) {
  return <View style={[styles.avatar,{width:size,height:size}]} accessible={false}><CompanionImage character={companionId(avatarId)} style={{ width: '100%', height: '100%' }} /></View>
}

function MobileInteraction({ item, onAnswer }: { item: Interaction; onAnswer: (answers: Record<string, string[]>) => Promise<void> }) {
  const { t } = useLocale(), [answers, setAnswers] = useState<Record<string, string[]>>({}), [busy, setBusy] = useState(false), [error, setError] = useState(false)
  return <View style={styles.interaction}><Text style={styles.author}>{item.title}</Text>{!!item.detail && <Text style={styles.caption}>{item.detail}</Text>}{item.questions.map(q => <View key={q.id}><Text>{q.text}</Text>{q.options?.map(o => <Button key={o.label} label={(answers[q.id]?.includes(o.label) ? '✓ ' : '') + o.label} onPress={() => setAnswers(old => ({ ...old, [q.id]: q.multiple ? old[q.id]?.includes(o.label) ? old[q.id].filter(value => value !== o.label) : [...(old[q.id] ?? []), o.label] : [o.label] }))} />)}<Field label={t('Your answer')} value={(answers[q.id] ?? []).filter(value => !q.options?.some(o => o.label === value)).join('\n')} onChangeText={value => setAnswers(old => ({ ...old, [q.id]: [...(old[q.id] ?? []).filter(value => q.options?.some(o => o.label === value)), ...(value ? [value] : [])] }))} /></View>)}{error && <Hint error>{t('Could not send the answer.')}</Hint>}<Button label={t('Submit answer')} busy={busy} onPress={() => { setBusy(true); setError(false); void onAnswer(answers).catch(() => setError(true)).finally(() => setBusy(false)) }} /></View>
}
const styles = StyleSheet.create({
  headerTitle:{flex:1,minWidth:0,gap:2},
  coordinatorAvatar:{width:34,height:34,borderRadius:12,backgroundColor:'#f1edf7',borderWidth:StyleSheet.hairlineWidth,borderColor:'#ded6eb',alignItems:'center',justifyContent:'center'},
  menuIdentity:{flexDirection:'row',alignItems:'center',gap:9,padding:10,borderBottomWidth:StyleSheet.hairlineWidth,borderBottomColor:line,marginBottom:3},
  memberGrid:{flexDirection:'row',flexWrap:'wrap',paddingVertical:12,rowGap:20},memberCell:{width:'33.333%',alignItems:'center',gap:7,paddingHorizontal:6},memberName:{fontSize:14,fontWeight:'500',color:ink,maxWidth:'100%'},
  profileHead:{alignItems:'center',gap:10,paddingVertical:12},profileIdentity:{fontSize:14,lineHeight:22,color:ink},
  actionsMenu:{position:'absolute',right:16,zIndex:21,elevation:8,minWidth:170,padding:5,borderWidth:StyleSheet.hairlineWidth,borderColor:line,borderRadius:12,backgroundColor:'#fff',boxShadow:'0 8px 24px rgba(0,0,0,0.12)'},
  actionItem:{flexDirection:'row',alignItems:'center',gap:10,paddingVertical:13,paddingHorizontal:12,borderRadius:7},actionText:{fontSize:14,color:ink},
  mentionMenu: { borderWidth: StyleSheet.hairlineWidth, borderColor: line, borderRadius: 12, backgroundColor: '#fff', padding: 10, gap: 5 }, mentionOption: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingVertical: 10, paddingHorizontal: 6 }, mentionName: { fontSize: 14, color: ink },
  notices: { flexGrow: 0, maxHeight: '35%' }, noticeList: { paddingHorizontal: 16, gap: 8 }, notice: { paddingVertical: 8, gap: 5 },
  sectionRow: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', marginTop: 10 },
  root: { flex: 1, backgroundColor: '#fff' }, header: { flexDirection: 'row', gap: 10, alignItems: 'center', paddingHorizontal: 13, paddingVertical: 8, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: line }, heading: { fontSize: 19, fontWeight: '600', color: ink }, caption: { fontSize: 12, color: muted, lineHeight: 19 }, list: { padding: 18, gap: 12 }, row: { flexDirection: 'row', gap: 12, alignItems: 'center', padding: 14, borderRadius: 12, backgroundColor: '#f6f6f8' }, rowText: { fontSize: 16, color: ink }, member: { flexDirection: 'row', alignItems: 'center' }, section: { color: muted, fontSize: 12, marginTop: 14 }, empty: { alignItems: 'center', gap: 18, paddingVertical: 50 }, messageList: { padding: 16, gap: 16 }, messageRow: { flexDirection: 'row', alignItems: 'flex-start', gap: 9 }, userRow: { justifyContent: 'flex-end' }, messageBody: { flexShrink: 1, maxWidth: '86%', gap: 6, alignItems: 'flex-start' }, userBody: { alignItems: 'flex-end', maxWidth: '90%' }, avatar: { width: 34, height: 34, padding: 3, flexShrink: 0, borderRadius: 17, borderWidth: StyleSheet.hairlineWidth, borderColor: line, backgroundColor: '#f7f7fa' }, message: { padding: 12, borderRadius: 14, maxWidth: '100%', gap: 6 }, bot: { borderTopLeftRadius: 4, borderWidth: StyleSheet.hairlineWidth, borderColor: line, backgroundColor: '#f8f8fa' }, user: { borderTopRightRadius: 4, backgroundColor: '#f1eef8' }, author: { fontSize: 12, color: muted, fontWeight: '600' }, run: { padding: 12, gap: 8 }, composer: { borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: line, padding: 12, gap: 7 }, inputRow: { flexDirection: 'row', alignItems: 'flex-end', gap: 10 }, input: { flex: 1, minHeight: 45, maxHeight: 150, borderRadius: 12, backgroundColor: '#f6f6f8', padding: 12, fontSize: 15, color: ink }, error: { flexDirection: 'row', alignItems: 'center', paddingHorizontal: 16 }, interaction: { borderWidth: 1, borderColor: line, borderRadius: 10, padding: 10, gap: 10 },
})

function QuestionCard({ question: q, onAnswer, onCancel }: { question: TeamQuestion; onAnswer: (text: string) => Promise<void>; onCancel: () => Promise<void> }) {
  const { t } = useLocale(); const [text, setText] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState(false)
  return <View style={[styles.interaction, { borderWidth: 0, padding: 0 }]}><Text>{q.text}</Text>{q.state === 'pending' ? <>{q.options?.length ? q.options.map(o => <Button key={o} label={(text === o ? '✓ ' : '') + o} onPress={() => setText(o)} />) : <Field label={t('Your answer')} value={text} onChangeText={setText} />}<Button label={t('Submit answer')} busy={busy} disabled={!text.trim()} onPress={() => { setBusy(true); setError(false); void onAnswer(text).catch(() => setError(true)).finally(() => setBusy(false)) }} /><Button label={t('Cancel question')} disabled={busy} onPress={() => { setBusy(true); setError(false); void onCancel().catch(() => setError(true)).finally(() => setBusy(false)) }} />{error && <Hint error>{t('Could not send the answer.')}</Hint>}</> : <Text>{q.state === 'answered' ? q.answer : t('Cancelled')}</Text>}</View>
}
