import { useEffect, useRef, useState, type ComponentRef } from 'react'
import { Alert, Animated, Easing, Pressable, ScrollView, StyleSheet, Text, useWindowDimensions, View } from 'react-native'
import { BookOpen, Briefcase, ChevronRight, HeartPulse, Layers2, LayoutDashboard, Map, MessageCircle, Plus, ShoppingCart, ChessKnight, Store, Wallet, Users, Library, Images, Settings2 } from 'lucide-react-native'
import { ApiError, type Controller, problem, type SessionRow } from './api'
import type { TranscriptCache } from '../../frontend/src/chat/transcriptCache'
import type { SpaceRow } from '../../frontend/src/spaces/bridge'
import { spaceIconName } from '../../frontend/src/spaces/icons'
import { Button, Field, Hint, Sheet, SheetScroll, useReducedMotion } from './ui'
import { SpaceActionsSheet } from './SpaceActionsSheet'
import { useSpaceCache } from '../../frontend/src/spaces/cacheContext'
import { availableTeams, type Team, type TeamWatch } from '../../frontend/src/team/types'
import { useLocale } from './locale'

const spaceIcons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }
type Props = {
  api: Controller; cache: TranscriptCache; active: boolean; selectedChat?: string; selectedSpace?: string; selectedMarket: boolean; selectedTeams: boolean; selectedTeam?:string; watchTeams:TeamWatch
  topInset: number; bottomInset: number
  close: (action?: () => void) => void
  onLibrary: () => void; onSettings: () => void
  onChat: (id: string) => void; onSpace: (id: string) => void; onModelSettings: () => void; onMarket: () => void; onTeams: (id:string) => void; onAddTeam:(action:'create'|'definitions')=>void
}
export function WorkspaceSidebar({ api, cache, active, selectedChat, selectedSpace, selectedMarket, selectedTeams, selectedTeam, watchTeams, topInset, bottomInset, close, onChat, onSpace, onModelSettings, onMarket, onTeams, onAddTeam, onLibrary, onSettings }: Props) {
  const spaceCache = useSpaceCache()
  const [teamMenuTop,setTeamMenuTop]=useState<number>()
  useEffect(()=>{if(!active)setTeamMenuTop(undefined)},[active])
  const [spaceActions, setSpaceActions] = useState<SpaceRow>()
  const { t } = useLocale(), { height } = useWindowDimensions()
  const [teams,setTeams]=useState<Team[]>([]), [teamsLoading,setTeamsLoading]=useState(true), [teamsError,setTeamsError]=useState(false)
  const [rows, setRows] = useState<SessionRow[]>([]), [spaces, setSpaces] = useState<SpaceRow[]>([])
  const [cursor, setCursor] = useState(''), [loading, setLoading] = useState(false), [creating, setCreating] = useState(false)
  const [error, setError] = useState(''), [spacesError, setSpacesError] = useState(false), [spacesLoading, setSpacesLoading] = useState(true)
  const [rename, setRename] = useState<SessionRow>(), [title, setTitle] = useState(''), [renaming, setRenaming] = useState(false)
  const [choice, setChoice] = useState<string>()
  const epoch = useRef(0), busy = useRef(false), chatScroll = useRef<ComponentRef<typeof ScrollView>>(null), teamScroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const reduced = useReducedMotion(), selection = useRef(new Animated.Value(0)).current
  const chats = [{ sessionId: api.mainSessionId, title: 'Go Bot', createdAt: '', isMain: true }, ...rows.filter(row => row.sessionId !== api.mainSessionId)]
  const selectedIndex = chats.findIndex(row => (choice ?? (!selectedSpace && !selectedMarket && !selectedTeams ? selectedChat : undefined)) === row.sessionId)
  const selectionRevealed = useRef(false)
  const highlightedSpace = choice ? (choice.startsWith('space:') ? choice.slice(6) : undefined) : selectedSpace
  const highlightedMarket = choice ? choice === 'market' : selectedMarket
  const highlightedTeam = choice ? (choice.startsWith('team:') ? choice.slice(5) : undefined) : selectedTeam
  const listHeight = Math.min(4 * 44, Math.max(44, (height - topInset - bottomInset - 220) / 3))
  const selectedTeamIndex = teams.findIndex(row => row.id === selectedTeam)
  useEffect(() => {
    if (!active || selectedTeamIndex < 0) return
    requestAnimationFrame(() => teamScroll.current?.scrollTo({y:Math.max(0,selectedTeamIndex*44-listHeight+44),animated:false}))
  }, [active, selectedTeamIndex, listHeight])
  useEffect(() => {
    if (!active) { selectionRevealed.current = false; return }
    if (selectedIndex < 0 || selectionRevealed.current) return
    selectionRevealed.current = true
    requestAnimationFrame(() => chatScroll.current?.scrollTo({ y: Math.max(0, selectedIndex * 44 - 88), animated: false }))
  }, [active, selectedIndex])
  const [, invalidate] = useState(0)
  useEffect(() => { if (active) setChoice(undefined) }, [active, selectedChat, selectedSpace, selectedMarket, selectedTeams, selectedTeam])
  useEffect(() => {
    if (selectedIndex < 0) return
    const animation = Animated.timing(selection, { toValue: selectedIndex * 44, duration: reduced ? 0 : 170, easing: Easing.out(Easing.cubic), useNativeDriver: true })
    animation.start(); return () => animation.stop()
  }, [selectedIndex, selection, reduced])
  async function loadChats(next = '') {
    const current = epoch.current
    setLoading(true)
    try {
      const result = await api.sessions(next)
      if (current !== epoch.current) return
      setRows(old => next ? [...old, ...result.sessions.filter(row => !old.some(item => item.sessionId === row.sessionId))] : result.sessions)
      setCursor(result.nextCursor ?? ''); setError('')
    } catch (error) { if (current === epoch.current) setError(problem(error, '无法读取会话。')) }
    finally { if (current === epoch.current) setLoading(false) }
  }
  async function loadSpaces() {
    const current = epoch.current
    try {
      const result = await api.request<SpaceRow[]>('/v1/spaces')
      if (current === epoch.current) { setSpaces(result.filter(row => !spaceCache.isDeleted(row.id))); setSpacesError(false) }
    } catch { if (current === epoch.current) setSpacesError(true) }
    finally { if (current === epoch.current) setSpacesLoading(false) }
  }
  async function loadTeams() {
    const current = epoch.current
    try {
      const result = await api.request<{teams:Team[]}>('/v1/teams')
      if (current === epoch.current) { setTeams(availableTeams(result.teams)); setTeamsError(false) }
    } catch { if (current === epoch.current) setTeamsError(true) }
    finally { if (current === epoch.current) setTeamsLoading(false) }
  }
  useEffect(() => {
    if (!active) return
    const abort = new AbortController()
    void watchTeams('', abort.signal, event => { if (['changed','deleted','resync'].includes(event.type)) void loadTeams() })
    return () => abort.abort()
  }, [active, api, watchTeams])
  useEffect(() => {
    if (!active) return
    void loadChats(); void loadSpaces()
    const unsubscribe = cache.subscribe('@sessions', () => void loadChats())
    const summaries = cache.subscribe('@summaries', () => invalidate(v => v + 1))
    const timer = setInterval(() => void loadSpaces(), 10000)
    return () => { epoch.current++; unsubscribe(); summaries(); clearInterval(timer) }
  }, [active, api, cache])
  useEffect(() => spaceCache.subscribe('@spaces', () => { setSpaces(rows => rows.filter(row => !spaceCache.isDeleted(row.id))); void loadSpaces() }), [spaceCache, api])
  async function createChat() {
    if (busy.current) return
    busy.current = true; setCreating(true)
    const current = epoch.current
    try {
      const result = await api.createSession()
      if (current === epoch.current) close(() => onChat(result.sessionId))
    } catch (error) {
      if (current === epoch.current) {
        setError(problem(error, '无法创建会话，请重试。'))
        if (error instanceof ApiError && error.code === 'model_default_required') close(onModelSettings)
      }
    } finally { busy.current = false; setCreating(false) }
  }
  async function archive(row: SessionRow, stop = false) {
    try {
      await api.archive(row.sessionId, stop); cache.delete(row.sessionId)
      if (selectedChat === row.sessionId) close(() => onChat(api.mainSessionId))
      else void loadChats()
    } catch (error) {
      if (!stop && error instanceof ApiError && ['session_has_schedule', 'session_busy'].includes(error.code)) {
        Alert.alert(t('停止并归档会话？'), t('将停止正在运行的会话和关联的启用中任务。会话记录和文件会保留。'), [
          { text: t('返回'), style: 'cancel' }, { text: t('停止并归档'), style: 'destructive', onPress: () => void archive(row, true) },
        ])
      } else setError(problem(error, '无法归档会话。'))
    }
  }
  function actions(row: SessionRow) {
    if (row.isMain) return
    Alert.alert(row.title || t('未命名会话'), undefined, [
      { text: t('返回'), style: 'cancel' },
      { text: t('重命名会话'), onPress: () => { setTitle(row.title || ''); setRename(row); setError('') } },
      { text: t('归档'), style: 'destructive', onPress: () => Alert.alert(t('归档此会话？'), t('会话将从列表隐藏。'), [
        { text: t('返回'), style: 'cancel' }, { text: t('归档'), style: 'destructive', onPress: () => void archive(row) },
      ]) },
    ])
  }
  async function saveTitle() {
    if (!rename || !title.trim() || renaming) return
    setRenaming(true)
    try { await api.rename(rename.sessionId, title); setRename(undefined); void loadChats() }
    catch { setError('无法重命名会话，请重试。') }
    finally { setRenaming(false) }
  }
  return <>
    <View testID="workspace-sidebar-sections" style={[styles.content, {paddingTop:topInset+14}]}>
      <View style={styles.accountRow}>
        <Text accessibilityRole="header" numberOfLines={1} style={styles.account}>{api.profile.account}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('Library')} onPress={() => close(onLibrary)} style={({ pressed }) => [styles.corner, pressed && styles.pressed]}><Images size={22} color="#343434" strokeWidth={1.7} /></Pressable>
        <Pressable accessibilityRole="button" accessibilityLabel={t('设置')} onPress={() => close(onSettings)} style={({ pressed }) => [styles.corner, pressed && styles.pressed]}><Settings2 size={22} color="#343434" strokeWidth={1.7} /></Pressable>
      </View>
      <View style={styles.sectionHead}>
        <Text style={styles.caption}>{t('会话')}</Text>
        <Pressable accessibilityRole="button" accessibilityLabel={t('新会话')} disabled={creating} onPress={() => void createChat()} hitSlop={8} style={({ pressed }) => [styles.add, pressed && styles.pressed]}><Plus size={19} color="#4b4b4b" strokeWidth={1.7} /></Pressable>
      </View>
      <ScrollView ref={chatScroll} testID="workspace-chats-scroll" style={{ marginHorizontal: -9, height: Math.min(chats.length * 44 + (cursor ? 40 : 0), listHeight), flexGrow:0, flexShrink:0 }} contentContainerStyle={{ paddingHorizontal: 9 }} bounces={false} nestedScrollEnabled
        showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled>
        <View>
          {selectedIndex >= 0 && <Animated.View pointerEvents="none" style={[styles.selection, { transform: [{ translateY: selection }] }]} />}
          {chats.map(row => <Pressable key={row.sessionId} accessibilityRole="button" accessibilityLabel={row.isMain ? 'Go Bot' : row.title || t('未命名会话')}
            accessibilityState={{ selected: row.sessionId === selectedChat && !highlightedSpace && !highlightedMarket && !selectedTeams }} disabled={creating}
            onPress={() => { setChoice(row.sessionId); close(() => onChat(row.sessionId)) }} onLongPress={() => actions(row)}
            style={({ pressed }) => [styles.row, pressed && styles.pressed]}>
            <MessageCircle size={24} color="#202020" strokeWidth={1.7} />
            <Text numberOfLines={1} style={styles.label}>{row.isMain ? 'Go Bot' : row.title || t('未命名会话')}</Text>
            {!!cache.summary(row.sessionId)?.pending && <View accessibilityLabel={t('待回答')} style={styles.attention} />}
          </Pressable>)}
          {!!cursor && <Pressable accessibilityRole="button" disabled={loading} onPress={() => void loadChats(cursor)} style={styles.more}><Text style={styles.note}>{t(loading ? '正在读取会话…' : '查看更早的会话')}</Text></Pressable>}
        </View>
      </ScrollView>
      {!!error && <Hint error>{t(error)}</Hint>}
      <View style={styles.divider} />
      <View style={styles.sectionHead}>
        <Text style={styles.caption}>{t('Teams')}</Text>
        <Pressable testID="workspace-team-add" accessibilityRole="button" accessibilityLabel={t('Team actions')} accessibilityState={{expanded:teamMenuTop!==undefined}} hitSlop={8} style={({pressed})=>[styles.add,pressed&&styles.pressed]} onPress={event=>setTeamMenuTop(teamMenuTop===undefined?Math.min(height-bottomInset-150,event.nativeEvent.pageY+18):undefined)}><Plus size={19} color="#4b4b4b" strokeWidth={1.7}/></Pressable>
      </View>
      <ScrollView ref={teamScroll} testID="workspace-teams-scroll" style={{marginHorizontal:-9,height:Math.min(Math.max(1,teams.length)*44,listHeight),flexGrow:0,flexShrink:0}} contentContainerStyle={{paddingHorizontal:9}} bounces={false} showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled>
        {teams.map(row => <Pressable key={row.id} testID={'workspace-team-'+row.id} accessibilityRole="button" accessibilityLabel={row.name} accessibilityState={{selected:row.id===highlightedTeam}} onPress={() => {setChoice('team:'+row.id);close(() => onTeams(row.id))}} style={({pressed})=>[styles.row,row.id===highlightedTeam&&styles.spaceSelected,pressed&&styles.pressed]}>
          <Users size={24} color="#494949" strokeWidth={1.7}/><Text numberOfLines={1} style={styles.label}>{row.name}</Text>
        </Pressable>)}
        {!teams.length && !teamsError && <Text style={styles.empty}>{t(teamsLoading?'Loading…':'No teams yet.')}</Text>}
        {teamsError && <Pressable accessibilityRole="button" onPress={()=>void loadTeams()} style={styles.more}><Text style={styles.note}>{t('Could not load teams.')+' '+t('Retry')}</Text></Pressable>}
      </ScrollView>
      <View style={styles.divider}/>
      <Text style={[styles.caption, styles.spacesCaption]}>{t('Spaces')}</Text>
      <ScrollView testID="workspace-spaces-scroll" style={styles.scroll} contentContainerStyle={{paddingHorizontal:9}} bounces={false} showsVerticalScrollIndicator keyboardShouldPersistTaps="handled" directionalLockEnabled>
      {spaces.filter(row => !spaceCache.isDeleted(row.id)).map(row => {
        const Icon = spaceIcons[spaceIconName(row.type)]
        return <Pressable key={row.id} accessibilityRole="button" accessibilityLabel={row.title} accessibilityState={{ selected: row.id === selectedSpace }}
          onLongPress={() => setSpaceActions(row)} onPress={() => { setChoice('space:' + row.id); close(() => onSpace(row.id)) }} style={({ pressed }) => [styles.row, row.id === highlightedSpace && styles.spaceSelected, pressed && styles.pressed]}>
          <Icon size={25} color="#494949" strokeWidth={1.65} /><Text numberOfLines={1} style={styles.label}>{row.title}</Text>
        </Pressable>
      })}
      {!spaces.length && !spacesError && <Text style={styles.empty}>{t(spacesLoading ? 'Loading…' : 'No spaces yet.')}</Text>}
      {spacesError && <Pressable accessibilityRole="button" onPress={() => void loadSpaces()} style={styles.more}><Text style={styles.note}>{t('无法读取空间，点击重试')}</Text></Pressable>}
      </ScrollView>
    </View>
    <View style={[styles.marketSection, { paddingBottom: bottomInset + 18 }]}>
      <Pressable testID="workspace-space-market-button" accessibilityRole="button" accessibilityLabel={t('Space market')} accessibilityState={{ selected: highlightedMarket }}
        onPress={() => { setChoice('market'); close(onMarket) }} style={({ pressed }) => [styles.marketButton, highlightedMarket && styles.marketSelected, pressed && styles.pressed]}>
        <Store size={22} color="#343434" strokeWidth={1.7} />
        <Text style={styles.marketLabel}>{t('Space market')}</Text>
        <ChevronRight size={17} color="#919191" strokeWidth={1.7} />
      </Pressable>
    </View>
    {teamMenuTop!==undefined&&<><Pressable accessibilityRole="button" accessibilityLabel={t('Close menu')} style={[StyleSheet.absoluteFill,{zIndex:20}]} onPress={()=>setTeamMenuTop(undefined)}/><View accessibilityRole="menu" accessibilityLabel={t('Team actions')} accessibilityViewIsModal style={[styles.teamMenu,{top:teamMenuTop}]}>
      <Pressable accessibilityRole="menuitem" accessibilityLabel={t('Definitions')} style={styles.teamMenuItem} onPress={()=>{setTeamMenuTop(undefined);close(()=>onAddTeam('definitions'))}}><Library size={17} color="#333"/><Text style={styles.teamMenuLabel}>{t('Definitions')}</Text></Pressable>
      <Pressable accessibilityRole="menuitem" accessibilityLabel={t('Create team')} style={styles.teamMenuItem} onPress={()=>{setTeamMenuTop(undefined);close(()=>onAddTeam('create'))}}><Plus size={17} color="#333"/><Text style={styles.teamMenuLabel}>{t('Create team')}</Text></Pressable>
    </View></>}
    {spaceActions && <SpaceActionsSheet space={spaceActions} onClose={() => setSpaceActions(undefined)} onUpdated={() => void loadSpaces()} />}
    {rename && <Sheet title={t('重命名会话')} onClose={() => setRename(undefined)} beforeDismiss={dismiss => { if (!renaming) dismiss() }}>{() => <SheetScroll>
      <Field label={t('会话标题')} value={title} onChangeText={setTitle} maxLength={160} autoFocus editable={!renaming} onSubmitEditing={() => void saveTitle()} />
      <Hint error>{t(error)}</Hint><Button label={t('保存')} primary busy={renaming} disabled={!title.trim()} onPress={() => void saveTitle()} />
    </SheetScroll>}</Sheet>}
  </>
}
const styles = StyleSheet.create({
  teamMenu:{position:'absolute',right:12,zIndex:21,elevation:8,minWidth:180,padding:5,borderWidth:StyleSheet.hairlineWidth,borderColor:'#e7e7e7',borderRadius:12,backgroundColor:'#fff',boxShadow:'0 8px 24px rgba(0,0,0,0.12)'},
  teamMenuItem:{flexDirection:'row',alignItems:'center',gap:10,paddingHorizontal:12,paddingVertical:13},teamMenuLabel:{fontSize:15,color:'#222'},
  scroll: { flex: 1, minHeight:0, marginHorizontal:-9 },
  marketSection: { paddingHorizontal: 18, paddingTop: 14, borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: '#e7e7e7' },
  marketButton: { minHeight: 52, flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 15, borderRadius: 17, borderWidth: 1, borderColor: '#e8e8eb', backgroundColor: '#f5f5f6' },
  marketSelected: { backgroundColor: '#e9e9ed', borderColor: '#dcdce1' },
  marketLabel: { flex: 1, color: '#222', fontSize: 16, lineHeight: 23, fontWeight: '500', letterSpacing: -.2 },
  content: { flex:1, paddingHorizontal: 18, minHeight:0 }, accountRow: { flexDirection: 'row', alignItems: 'center', marginBottom: 10, marginRight: -10 }, corner: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center' }, account: { flex: 1, fontSize: 24, lineHeight: 31, fontWeight: '600', color: '#171717', letterSpacing: -.5 },
  sectionHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', height: 20, marginBottom: 4 },
  caption: { fontSize: 12, lineHeight: 16, fontWeight: '500', color: '#a3a3a3', textTransform: 'uppercase' }, add: { width: 28, height: 26, alignItems: 'center', justifyContent: 'center', borderRadius: 14 },
  row: { height: 44, flexDirection: 'row', alignItems: 'center', gap: 14, paddingHorizontal: 14, borderRadius: 23, marginHorizontal: -9 },
  label: { flex: 1, color: '#181818', fontSize: 18, lineHeight: 24, letterSpacing: -.3, fontWeight: '400' },
  selection: { position: 'absolute', left: -9, right: -9, top: 0, height: 44, borderRadius: 23, backgroundColor: '#f0f0f2' },
  pressed: { backgroundColor: '#e6e6e6', transform: [{ scale: .988 }] }, spaceSelected: { backgroundColor: '#f0f0f2' },
  divider: { height: StyleSheet.hairlineWidth, backgroundColor: '#e7e7e7', marginTop: 8, marginBottom: 10 }, spacesCaption: { marginBottom: 8 },
  attention: { width: 5, height: 5, borderRadius: 3, backgroundColor: '#bd8738' }, more: { minHeight: 40, justifyContent: 'center' }, note: { fontSize: 12, color: '#777' }, empty: { color: '#888', fontSize: 14, lineHeight: 22, paddingTop: 12 },
})
