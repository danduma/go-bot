import { CompanionImage } from './Companion'
import { companions, companionId } from '../../frontend/src/companions/catalog'
import { useEffect, useState, type ReactNode } from 'react'
import { uuid } from 'expo-modules-core'
import {
  ActivityIndicator,
  FlatList,
  Keyboard,
  TextInput,
  Pressable,
  ScrollView,
  StyleSheet,
  Switch,
  Text,
  View,
} from 'react-native'
import { ArrowLeft, ChevronDown, X, Plus, Search, SlidersHorizontal, Users, MoreHorizontal, Check } from 'lucide-react-native'
import {
  Button,
  Field,
  Hint,
  IconButton,
  Sheet,
  SheetScroll,
  ink,
  muted,
  line,
} from './ui'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { useLocale } from './locale'
import type {
  Bot,
  Engine,
  Team,
  TeamRequest,
} from '../../frontend/src/team/types'
import { teamPath, write } from '../../frontend/src/team/types'
import {
  botReferences,
  createDefinedTeam,
  addDefinedBot,
  copyBotDefinition,
  definitionError,
  definitionMember,
  definitionPath,
  emptyBot,
  emptyTeamDefinition,
  instanceBody,
  isBuiltin,
  resolveTeamDefinition,
  saveBotDefinition,
  saveTeamDefinition,
  type BotDefinition,
  type BotDraft,
  type DefinitionCatalog,
  type MemberDraft,
  type TeamDefinition,
  type TeamDefinitionDraft,
} from '../../frontend/src/team/definitions'

const emptyCatalog: DefinitionCatalog = { bots: [], teams: [] }
export type MobileSetupMode =
  | { kind: 'create' }
  | { kind: 'add'; team: Team }
  | { kind: 'bot'; team: Team; bot: Bot }
  | { kind: 'team'; team: Team }
function BotFields({
  value,
  onChange,
}: {
  value: BotDraft
  onChange: (b: BotDraft) => void
}) {
  const { t } = useLocale()
  return (
    <>
      <Field
        label={t('Bot name')}
        value={value.name}
        maxLength={160}
        onChangeText={(name) => onChange({ ...value, name })}
      />
      <Field
        label={t('Title')}
        value={value.title}
        maxLength={160}
        placeholder={t('For example: Backend engineer')}
        onChangeText={(title) => onChange({ ...value, title })}
      />
      <Text style={styles.caption}>{t('Avatar')}</Text>
      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={{ gap: 8 }}
      >
        {companions.map((row) => (
          <Pressable
            key={row.id}
            accessibilityRole="button"
            accessibilityLabel={t(row.name)}
            accessibilityState={{
              selected: companionId(value.avatarId) === row.id,
            }}
            onPress={() => onChange({ ...value, avatarId: row.id })}
            style={{
              borderRadius: 12,
              borderWidth: 1,
              borderColor: companionId(value.avatarId) === row.id ? ink : line,
              padding: 4,
            }}
          >
            <CompanionImage
              character={row.id}
              style={{ width: 42, height: 42 }}
            />
          </Pressable>
        ))}
      </ScrollView>
      <Field
        label={t('Identity')}
        value={value.identity}
        multiline
        maxLength={65536}
        onChangeText={(identity) => onChange({ ...value, identity })}
      />
    </>
  )
}
const validBot = (b: BotDraft) =>
  Boolean(b.name.trim() && b.title.trim() && b.identity.trim())
function Picker({
  kind,
  catalog,
  onClose,
  onSelect,
  blank = false,
}: {
  kind: 'bots' | 'teams'
  catalog: DefinitionCatalog
  onClose: () => void
  onSelect: (id: string) => void
  blank?: boolean
}) {
  const { t } = useLocale(),
    [search, setSearch] = useState('')
  return (
    <Sheet
      title={t(kind === 'bots' ? 'Bot definition' : 'Team definition')}
      onClose={onClose}
    >
      <SheetScroll>
        <Field
          label={t('Search definitions')}
          value={search}
          onChangeText={setSearch}
        />
        {blank && (
          <Button label={t('Blank team')} onPress={() => onSelect('')} />
        )}
        {[true, false].map((builtin) => (
          <View key={String(builtin)} style={styles.stack}>
            <Text style={styles.caption}>
              {t(builtin ? 'Built-in' : 'Custom')}
            </Text>
            {catalog[kind]
              .filter(
                (row) =>
                  isBuiltin(row.id) === builtin &&
                  (row.name + ('title' in row ? row.title : ''))
                    .toLowerCase()
                    .includes(search.toLowerCase()),
              )
              .map((row) => (
                <Pressable
                  key={row.id}
                  style={styles.card}
                  accessibilityRole="button"
                  onPress={() => onSelect(row.id)}
                >
                  <Text style={styles.name}>{row.name}</Text>
                  <Text style={styles.caption}>
                    {'title' in row ? row.title : row.instructions}
                  </Text>
                </Pressable>
              ))}
          </View>
        ))}
        <Button
          label={t(
            kind === 'bots' ? 'New Bot definition' : 'New Team definition',
          )}
          onPress={() => onSelect('__new')}
        />
      </SheetScroll>
    </Sheet>
  )
}
export function MobileDefinitionEditor({
  request,
  catalog,
  kind,
  initial,
  onClose,
  onSaved,
  nested = false,
}: {
  request: TeamRequest
  catalog: DefinitionCatalog
  kind: 'bots' | 'teams'
  initial?: BotDefinition | TeamDefinition
  onClose: () => void
  onSaved: (row: BotDefinition | TeamDefinition) => void
  nested?: boolean
}) {
  const { t } = useLocale(),
    [bot, setBot] = useState<BotDraft>(() =>
      initial && 'identity' in initial ? { ...initial } : emptyBot(),
    ),
    [team, setTeam] = useState<TeamDefinitionDraft>(() =>
      initial && 'botDefinitionIds' in initial
        ? { ...initial, newBots: [] }
        : emptyTeamDefinition(),
    )
  const [pick, setPick] = useState(false),
    [newBot, setNewBot] = useState(false),
    [localBot, setLocalBot] = useState(emptyBot),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  const available = { ...catalog, bots: [...catalog.bots, ...team.newBots] },
    refs = bot.id ? botReferences(catalog, bot.id) : []
  async function save() {
    setBusy(true)
    setError('')
    try {
      onSaved(
        kind === 'bots'
          ? await saveBotDefinition(request, bot)
          : await saveTeamDefinition(request, team),
      )
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Sheet
      title={t(
        initial?.id
          ? 'Edit definition'
          : kind === 'bots'
            ? 'New Bot definition'
            : 'New Team definition',
      )}
      onClose={() => {
        if (!busy) onClose()
      }}
    >
      <SheetScroll>
        {kind === 'bots' ? (
          <>
            <BotFields value={bot} onChange={setBot} />
            {refs.length > 0 && (
              <Text style={styles.caption}>
                {t('Used by Team definitions')}:{' '}
                {refs.map((row) => row.name).join(', ')}.{' '}
                {t('Changes apply to future teams only.')}
              </Text>
            )}
          </>
        ) : (
          <>
            <Field
              label={t('Team name')}
              value={team.name}
              maxLength={160}
              onChangeText={(name) => setTeam({ ...team, name })}
            />
            <Field
              label={t('Team instructions')}
              value={team.instructions}
              multiline
              maxLength={65536}
              onChangeText={(instructions) =>
                setTeam({ ...team, instructions })
              }
            />
            <Text style={styles.name}>{t('Members')}</Text>
            {team.botDefinitionIds.map((id, index) => {
              const b = available.bots.find((row) => row.id === id)
              return (
                <View key={index} style={styles.row}>
                  <View style={{ flex: 1 }}>
                    <Text>{b?.name}</Text>
                    <Text style={styles.caption}>{b?.title}</Text>
                  </View>
                  <IconButton
                    label={t('Remove member')}
                    onPress={() =>
                      setTeam({
                        ...team,
                        botDefinitionIds: team.botDefinitionIds.filter(
                          (_, i) => i !== index,
                        ),
                      })
                    }
                  >
                    <X size={17} color={muted} />
                  </IconButton>
                </View>
              )
            })}
            <Button
              label={t('Add member definition')}
              disabled={team.botDefinitionIds.length >= 32}
              onPress={() => setPick(true)}
            />
            <Text style={styles.caption}>
              {t(
                'Member definitions are referenced. Existing teams stay independent.',
              )}
            </Text>
          </>
        )}
        <Hint error>{t(error)}</Hint>
        <Button
          primary
          label={t(nested ? 'Save and select' : 'Save definition')}
          busy={busy}
          disabled={kind === 'bots' ? !validBot(bot) : !team.name.trim()}
          onPress={() => void save()}
        />
        {pick && (
          <Picker
            kind="bots"
            catalog={available}
            onClose={() => setPick(false)}
            onSelect={(id) => {
              setPick(false)
              if (id === '__new') {
                setLocalBot(emptyBot())
                setNewBot(true)
              } else
                setTeam({
                  ...team,
                  botDefinitionIds: [...team.botDefinitionIds, id],
                })
            }}
          />
        )}
        {newBot && (
          <Sheet
            title={t('New Bot definition')}
            onClose={() => setNewBot(false)}
          >
            <SheetScroll>
              <BotFields value={localBot} onChange={setLocalBot} />
              <Text style={styles.caption}>
                {t(
                  'This definition is saved together with the Team definition.',
                )}
              </Text>
              <Button
                primary
                label={t('Add to Team definition')}
                disabled={!validBot(localBot)}
                onPress={() => {
                  const row = { ...localBot, id: 'user:' + uuid.v4() }
                  setTeam({
                    ...team,
                    newBots: [...team.newBots, row],
                    botDefinitionIds: [...team.botDefinitionIds, row.id],
                  })
                  setNewBot(false)
                }}
              />
            </SheetScroll>
          </Sheet>
        )}
      </SheetScroll>
    </Sheet>
  )
}
export function TeamDefinitionLibrary({
  request,
  onBack,
  topInset,
  teams,
  engines,
  initialTeamId,
  onOpenTeam,
}: {
  request: TeamRequest
  onBack: () => void
  topInset: number
  teams: Team[]
  engines: Engine[]
  initialTeamId?: string
  onOpenTeam: (id: string) => void
}) {
  const insets=useSafeAreaInsets()
  const { t } = useLocale(),
    [catalog, setCatalog] = useState(emptyCatalog),
    [kind, setKind] = useState<'bots' | 'teams'>('teams'),
    [filter, setFilter] = useState(''),
    [search, setSearch] = useState(''),
    [editor, setEditor] = useState<{
      initial?: BotDefinition | TeamDefinition
    }>(),
    [deleting, setDeleting] = useState<BotDefinition | TeamDefinition>(),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(''),
    [loading, setLoading] = useState(true)
  const [adding, setAdding] = useState<BotDefinition>(),
    [engineRef, setEngineRef] = useState(engines[0]?.id ?? '')
  useEffect(() => {if(!engineRef&&engines[0])setEngineRef(engines[0].id)},[engines,engineRef])
  const [sourceOpen,setSourceOpen]=useState(false), [actionRow,setActionRow]=useState<BotDefinition|TeamDefinition>(), [previewRow,setPreviewRow]=useState<BotDefinition|TeamDefinition>(), [creatingId,setCreatingId]=useState('')
  const sourceLabel=t(filter===''?'All definitions':filter==='builtin'?'Built-in':'Custom')
  const rows:(BotDefinition|TeamDefinition)[]=catalog[kind].filter(row=>(!filter||row.id.startsWith(filter+':'))&&(row.name+('identity' in row?row.title+row.identity:row.instructions)).toLowerCase().includes(search.trim().toLowerCase()))
  async function create(row: TeamDefinition) {
    setBusy(true)
    setCreatingId(row.id)
    setError('')
    try {
      const result = await createDefinedTeam(request, row, catalog, engineRef)
      onOpenTeam(result.team.id)
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setBusy(false)
      setCreatingId('')
    }
  }
  async function load() {
    setLoading(true)
    try {
      setCatalog(await request<DefinitionCatalog>(definitionPath))
      setError('')
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => {
    void load()
  }, [request])
  return (
    <View style={libraryStyles.page}>
      <View style={[libraryStyles.chrome, {paddingTop:topInset+4}]}>
        <View style={libraryStyles.header}>
          <IconButton label={t('Back')} onPress={onBack}><ArrowLeft size={21} color={ink}/></IconButton>
          <Text accessibilityRole="header" style={libraryStyles.heading}>{t('Definitions')}</Text>
          <IconButton label={t(kind==='bots'?'New Bot definition':'New Team definition')} onPress={()=>setEditor({})} style={libraryStyles.newButton}><Plus size={21} color={ink}/></IconButton>
        </View>
        <View accessibilityRole="tablist" style={libraryStyles.segment}>
          {(['teams','bots'] as const).map(key=><Pressable key={key} accessibilityRole="tab" accessibilityLabel={t(key==='bots'?'Bot definitions':'Team definitions')} accessibilityState={{selected:kind===key}} onPress={()=>setKind(key)} style={[libraryStyles.tab,kind===key&&libraryStyles.tabSelected]}><Text style={[libraryStyles.tabText,kind===key&&libraryStyles.tabTextSelected]}>{t(key==='teams'?'Teams':'Bots')}</Text></Pressable>)}
        </View>
        <View style={libraryStyles.searchRow}>
          <View style={libraryStyles.search}>
            <Search size={18} color={muted} strokeWidth={1.7}/>
            <TextInput accessibilityLabel={t('Search definitions')} placeholder={t(kind==='bots'?'Search names or roles':'Search teams')} placeholderTextColor={muted} value={search} onChangeText={setSearch} autoCapitalize="none" autoCorrect={false} returnKeyType="search" clearButtonMode="while-editing" style={libraryStyles.searchInput}/>
          </View>
          <IconButton label={t('Source')+' · '+sourceLabel} onPress={()=>{Keyboard.dismiss();setSourceOpen(true)}} style={libraryStyles.filterButton}><SlidersHorizontal size={19} color={ink}/>{!!filter&&<View style={libraryStyles.filterDot}/>}</IconButton>
        </View>
      </View>
      <FlatList<BotDefinition|TeamDefinition>
        key={kind+':'+filter}
        testID="team-definition-list"
        data={rows}
        keyExtractor={row=>row.id}
        style={libraryStyles.list}
        contentContainerStyle={[libraryStyles.listContent,{paddingBottom:Math.max(insets.bottom,20)+12}]}
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="on-drag"
        showsVerticalScrollIndicator={false}
        ListHeaderComponent={<>
          <View style={libraryStyles.summary}><Text style={libraryStyles.summaryText}>{sourceLabel}</Text><Text style={libraryStyles.summaryText}>{t('{count} definitions',{count:rows.length})}</Text></View>
          {engines.length>1&&<View style={{marginBottom:14}}><EnginePicker engines={engines} value={engineRef} onChange={setEngineRef}/></View>}
          {!!error&&<View style={libraryStyles.feedback}><Hint error>{t(error)}</Hint><Button label={t('Retry')} onPress={()=>void load()}/></View>}
        </>}
        ListEmptyComponent={loading?<ActivityIndicator style={{marginTop:40}} color={muted}/>:<View style={libraryStyles.empty}><Users size={27} color={muted}/><Text style={libraryStyles.emptyTitle}>{t(search?'No matching definitions':'No definitions yet.')}</Text></View>}
        ItemSeparatorComponent={()=> <View style={{height:12}}/>}
        renderItem={({item:row})=>{
          const bot='identity' in row
          const members=bot?[]:row.botDefinitionIds.map(id=>catalog.bots.find(member=>member.id===id)).filter((member):member is BotDefinition=>!!member)
          return <View style={libraryStyles.card}>
            <View style={libraryStyles.cardTop}>
              <Pressable accessibilityRole="button" accessibilityLabel={t('View definition')+': '+row.name} style={libraryStyles.identity} onPress={()=>setPreviewRow(row)}>
                {bot?<DefinitionAvatar avatarId={row.avatarId}/>:<View style={libraryStyles.teamIcon}><Users size={22} color="#555b64" strokeWidth={1.6}/></View>}
                <View style={libraryStyles.identityCopy}>
                  <View style={libraryStyles.nameLine}><Text numberOfLines={1} style={libraryStyles.name}>{row.name}</Text><Text style={libraryStyles.badge}>{t(isBuiltin(row.id)?'Built-in':'Custom')}</Text></View>
                  {bot&&<Text numberOfLines={1} style={libraryStyles.role}>{row.title}</Text>}
                </View>
              </Pressable>
              {bot&&<DefinitionAction label={t('Add Bot')} disabled={busy} onPress={()=>setAdding(row)} secondary/>}
              {!isBuiltin(row.id)&&<Pressable accessibilityRole="button" accessibilityLabel={t('Definition actions')+': '+row.name} disabled={busy} hitSlop={5} style={libraryStyles.more} onPress={()=>setActionRow(row)}><MoreHorizontal size={19} color={muted}/></Pressable>}
            </View>
            <Pressable accessibilityRole="button" accessibilityLabel={t('View definition')+': '+row.name} onPress={()=>setPreviewRow(row)}><Text numberOfLines={2} style={libraryStyles.description}>{bot?row.identity:row.instructions}</Text></Pressable>
            {!bot&&<View style={libraryStyles.cardBottom}>
              <Pressable accessibilityRole="button" accessibilityLabel={t('Members')+': '+row.name} style={libraryStyles.crew} onPress={()=>setPreviewRow(row)}>
                <View style={libraryStyles.avatars}>{members.slice(0,4).map((member,index)=><View key={member.id} style={[libraryStyles.smallAvatar,index>0&&{marginLeft:-7}]}><DefinitionAvatar avatarId={member.avatarId} size={23}/></View>)}</View>
                <Text numberOfLines={1} style={libraryStyles.crewLabel}>{t('{count} members',{count:members.length})}</Text>
              </Pressable>
              <DefinitionAction label={t('Create team')} disabled={busy||!engineRef} loading={creatingId===row.id} onPress={()=>void create(row)}/>
            </View>}
          </View>
        }}/>
      {sourceOpen&&<Sheet title={t('Source')} onClose={()=>setSourceOpen(false)}>{dismiss=><SheetScroll>{(['','builtin','user'] as const).map(key=><Pressable key={key} accessibilityRole="radio" accessibilityState={{checked:filter===key}} style={libraryStyles.option} onPress={()=>dismiss(()=>setFilter(key))}><Text style={libraryStyles.optionText}>{t(key===''?'All definitions':key==='builtin'?'Built-in':'Custom')}</Text>{filter===key&&<Check size={19} color={ink}/>}</Pressable>)}</SheetScroll>}</Sheet>}
      {actionRow&&<Sheet title={actionRow.name} onClose={()=>setActionRow(undefined)}>{dismiss=><SheetScroll>
        <Button label={t('Edit')} onPress={()=>dismiss(()=>setEditor({initial:actionRow}))}/>
        <Button label={t('Delete')} dangerTone onPress={()=>dismiss(()=>setDeleting(actionRow))}/>
      </SheetScroll>}</Sheet>}
      {previewRow&&<Sheet title={previewRow.name} onClose={()=>setPreviewRow(undefined)}>{dismiss=><SheetScroll>
        {'identity' in previewRow?<>
          <View style={libraryStyles.previewIdentity}><DefinitionAvatar avatarId={previewRow.avatarId} size={64}/><Text style={libraryStyles.previewRole}>{previewRow.title}</Text></View>
          <Text style={libraryStyles.fullDescription}>{previewRow.identity}</Text>
          <Button label={t('Add Bot')} primary disabled={busy} onPress={()=>dismiss(()=>setAdding(previewRow))}/>
        </>:<>
          <Text style={libraryStyles.fullDescription}>{previewRow.instructions}</Text>
          {previewRow.botDefinitionIds.map(id=>{const member=catalog.bots.find(row=>row.id===id);return member&&<View key={id} style={libraryStyles.previewMember}><DefinitionAvatar avatarId={member.avatarId}/><View style={{flex:1}}><Text style={libraryStyles.name}>{member.name}</Text><Text style={libraryStyles.role}>{member.title}</Text></View></View>})}
          <Button label={t('Create team')} primary disabled={busy||!engineRef} onPress={()=>dismiss(()=>void create(previewRow))}/>
        </>}
      </SheetScroll>}</Sheet>}
      {adding && (
        <AddDefinitionBotSheet
          request={request}
          definition={adding}
          teams={teams.filter((team) => !team.archived && !team.deleting)}
          engines={engines}
          initialTeamId={initialTeamId}
          onClose={() => setAdding(undefined)}
          onAdded={onOpenTeam}
          onShowTeams={() => {
            setAdding(undefined)
            setKind('teams')
          }}
        />
      )}
      {editor && (
        <MobileDefinitionEditor
          request={request}
          catalog={catalog}
          kind={kind}
          initial={editor.initial}
          onClose={() => setEditor(undefined)}
          onSaved={() => {
            setEditor(undefined)
            void load()
          }}
        />
      )}
      {deleting && (
        <Sheet
          title={t('Delete definition')}
          onClose={() => {
            if (!busy) setDeleting(undefined)
          }}
        >
          <SheetScroll>
            <Text style={styles.name}>{deleting.name}</Text>
            <Text>{t('Existing teams will not be changed.')}</Text>
            <Hint error>{t(error)}</Hint>
            <Button
              dangerTone
              label={t('Delete')}
              busy={busy}
              onPress={() => {
                setBusy(true)
                void request(
                  definitionPath +
                    '/' +
                    kind +
                    '/' +
                    encodeURIComponent(deleting.id),
                  { method: 'DELETE' },
                )
                  .then(() => {
                    setDeleting(undefined)
                    return load()
                  })
                  .catch((err) => setError(definitionError(err)))
                  .finally(() => setBusy(false))
              }}
            />
          </SheetScroll>
        </Sheet>
      )}
    </View>
  )
}
function DefinitionAvatar({avatarId,size=44}:{avatarId?:string;size?:number}) {
  return <View style={[libraryStyles.avatar,{width:size,height:size,borderRadius:size*.32}]}><CompanionImage character={companionId(avatarId)} style={{width:'100%',height:'100%'}}/></View>
}
function DefinitionAction({label,disabled,loading,onPress,secondary=false}:{label:string;disabled?:boolean;loading?:boolean;onPress:()=>void;secondary?:boolean}) {
  return <Pressable accessibilityRole="button" accessibilityLabel={label} accessibilityState={{disabled:!!disabled,busy:!!loading}} disabled={disabled} onPress={onPress} hitSlop={4} style={({pressed})=>[libraryStyles.action,secondary&&libraryStyles.secondaryAction,disabled&&{opacity:.4},pressed&&{opacity:.7}]}>{loading?<ActivityIndicator size="small" color={secondary?ink:'#fff'}/>:<>{secondary&&<Plus size={14} color={ink}/>}<Text style={[libraryStyles.actionLabel,secondary&&{color:ink}]}>{label}</Text></>}</Pressable>
}

export function MobileTeamSetup({
  mode,
  request,
  engines,
  onClose,
  onSaved,
  extra,
}: {
  mode: MobileSetupMode
  request: TeamRequest
  engines: Engine[]
  onClose: () => void
  onSaved: (id?: string) => void
  extra?: ReactNode
}) {
  const { t } = useLocale(),
    [catalog, setCatalog] = useState(emptyCatalog),
    [name, setName] = useState('team' in mode ? mode.team.name : ''),
    [instructions, setInstructions] = useState(
      'team' in mode ? mode.team.instructions : '',
    ),
    [origin, setOrigin] = useState<string>(),
    [members, setMembers] = useState<MemberDraft[]>([]),
    [member, setMember] = useState<MemberDraft>(() =>
      mode.kind === 'bot'
        ? { ...mode.bot }
        : { ...emptyBot(), engineRef: engines[0]?.id ?? '' },
    )
  const [picker, setPicker] = useState<'bots' | 'teams'>(),
    [editor, setEditor] = useState<{
      kind: 'bots' | 'teams'
      initial?: BotDefinition
    }>(),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(''),
    [expanded, setExpanded] = useState<number>(),
    [deleteOpen, setDeleteOpen] = useState(false),
    [deleteWorkspace, setDeleteWorkspace] = useState(false)
  useEffect(()=>{if(mode.kind!=='bot'&&engines[0])setMember(old=>old.engineRef?old:{...old,engineRef:engines[0].id})},[engines,mode.kind])
  useEffect(() => {
    void request<DefinitionCatalog>(definitionPath)
      .then(setCatalog)
      .catch((err) => setError(definitionError(err)))
  }, [request])
  function useDefinition(
    row: BotDefinition | TeamDefinition,
    next: DefinitionCatalog,
  ) {
    if ('identity' in row) {
      if (mode.kind === 'create')
        setMembers((old) => [
          ...old,
          definitionMember(row, engines[0]?.id ?? ''),
        ])
      else setMember(definitionMember(row, engines[0]?.id ?? ''))
    } else {
      setName(row.name)
      setInstructions(row.instructions)
      setOrigin(row.id)
      setMembers(resolveTeamDefinition(row, next, engines[0]?.id ?? ''))
    }
  }
  async function save() {
    setBusy(true)
    setError('')
    try {
      if (mode.kind === 'create') {
        const next = await request<{ team: Team }>(
          '/v1/teams',
          write('POST', {
            name,
            instructions,
            originDefinitionId: origin,
            bots: members.map(instanceBody),
          }),
        )
        onSaved(next.team.id)
      } else if (mode.kind === 'team') {
        await request(
          teamPath(mode.team.id),
          write('PATCH', { name, instructions }),
        )
        onSaved()
      } else {
        await request(
          teamPath(mode.team.id) +
            '/bots' +
            (mode.kind === 'bot' ? '/' + mode.bot.id : ''),
          write(mode.kind === 'bot' ? 'PUT' : 'POST', instanceBody(member)),
        )
        onSaved()
      }
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setBusy(false)
    }
  }
  const invalid =
    mode.kind === 'create'
      ? !name.trim() || members.some((b) => !validBot(b) || !b.engineRef)
      : mode.kind === 'team'
        ? !name.trim()
        : !validBot(member) || !member.engineRef
  const title =
    mode.kind === 'create'
      ? 'Create team'
      : mode.kind === 'team'
        ? 'Manage team'
        : mode.kind === 'add'
          ? 'Add member'
          : 'Edit Bot'
  return (
    <Sheet
      title={t(title)}
      onClose={() => {
        if (!busy) onClose()
      }}
    >
      <SheetScroll>
        {(mode.kind === 'create' || mode.kind === 'add') && (
          <Button
            label={t(
              mode.kind === 'create' ? 'Team definition' : 'Bot definition',
            )}
            onPress={() => setPicker(mode.kind === 'create' ? 'teams' : 'bots')}
          >
            <ChevronDown size={16} color={ink} />
          </Button>
        )}
        {mode.kind === 'create' || mode.kind === 'team' ? (
          <>
            <Field
              label={t('Team name')}
              value={name}
              maxLength={160}
              onChangeText={setName}
            />
            <Field
              label={t('Team instructions')}
              value={instructions}
              multiline
              maxLength={65536}
              onChangeText={setInstructions}
            />
            {mode.kind === 'create' && (
              <>
                <Text style={styles.name}>{t('Members')}</Text>
                {members.map((b, index) => (
                  <View key={index} style={styles.card}>
                    <Pressable
                      accessibilityRole="button"
                      onPress={() =>
                        setExpanded(expanded === index ? undefined : index)
                      }
                    >
                      <Text style={styles.name}>
                        {b.name} — {b.title}
                      </Text>
                    </Pressable>
                    {expanded === index && (
                      <>
                        <BotFields
                          value={b}
                          onChange={(value) =>
                            setMembers(
                              members.map((row, i) =>
                                i === index ? { ...row, ...value } : row,
                              ),
                            )
                          }
                        />
                        <EnginePicker
                          engines={engines}
                          value={b.engineRef}
                          onChange={(engineRef) =>
                            setMembers(
                              members.map((row, i) =>
                                i === index ? { ...row, engineRef } : row,
                              ),
                            )
                          }
                        />
                        <Button
                          label={t('Remove member')}
                          onPress={() =>
                            setMembers(members.filter((_, i) => i !== index))
                          }
                        />
                      </>
                    )}
                  </View>
                ))}
                <Button
                  label={t('Add member definition')}
                  disabled={members.length >= 32}
                  onPress={() => setPicker('bots')}
                />
                <Text style={styles.caption}>
                  {t('These changes apply to this team only.')}
                </Text>
              </>
            )}
          </>
        ) : (
          <>
            <BotFields
              value={member}
              onChange={(value) => setMember({ ...member, ...value })}
            />
            <EnginePicker
              engines={engines}
              value={member.engineRef}
              onChange={(engineRef) => setMember({ ...member, engineRef })}
            />
            {mode.kind === 'bot' && (
              <Button
                label={t('Save as Bot definition')}
                onPress={() =>
                  setEditor({
                    kind: 'bots',
                    initial: { ...copyBotDefinition(member as Bot), id: '' },
                  })
                }
              />
            )}
            {extra}
          </>
        )}
        <Hint error>{t(error)}</Hint>
        <Button
          primary
          label={t(
            mode.kind === 'create'
              ? 'Create team'
              : mode.kind === 'add'
                ? 'Add member'
                : 'Save',
          )}
          disabled={invalid}
          busy={busy}
          onPress={() => void save()}
        />
        {mode.kind === 'team' && (
          <Button
            dangerTone
            label={t('Delete team')}
            onPress={() => setDeleteOpen(true)}
          />
        )}
        {picker && (
          <Picker
            kind={picker}
            catalog={catalog}
            blank={picker === 'teams'}
            onClose={() => setPicker(undefined)}
            onSelect={(id) => {
              const kind = picker
              setPicker(undefined)
              if (id === '__new') {
                setEditor({ kind })
                return
              }
              if (!id) {
                setName('')
                setInstructions('')
                setOrigin(undefined)
                setMembers([])
                return
              }
              const row = catalog[kind].find((row) => row.id === id)
              if (row) useDefinition(row, catalog)
            }}
          />
        )}
        {editor && (
          <MobileDefinitionEditor
            request={request}
            catalog={catalog}
            kind={editor.kind}
            initial={editor.initial}
            nested
            onClose={() => setEditor(undefined)}
            onSaved={(row) => {
              void request<DefinitionCatalog>(definitionPath)
                .then((next) => {
                  setCatalog(next)
                  setEditor(undefined)
                  if (mode.kind !== 'bot') useDefinition(row, next)
                })
                .catch((err) => setError(definitionError(err)))
            }}
          />
        )}
        {deleteOpen && 'team' in mode && (
          <Sheet
            title={t('Delete team')}
            onClose={() => {
              if (!busy) setDeleteOpen(false)
            }}
          >
            <SheetScroll>
              <Text style={styles.name}>{mode.team.name}</Text>
              <Text>
                {t(
                  'This removes the team and its group, private chats and execution sessions. Definitions are kept.',
                )}
              </Text>
              <View style={styles.row}>
                <Switch
                  accessibilityLabel={t(
                    'Also delete files in the shared workspace',
                  )}
                  value={deleteWorkspace}
                  onValueChange={setDeleteWorkspace}
                />
                <Text style={{ flex: 1 }}>
                  {t('Also delete files in the shared workspace')}
                </Text>
              </View>
              <Hint error>{t(error)}</Hint>
              <Button
                dangerTone
                label={t('Delete team')}
                busy={busy}
                onPress={() => {
                  setBusy(true)
                  setError('')
                  void request(
                    teamPath(mode.team.id) +
                      '?deleteWorkspace=' +
                      deleteWorkspace,
                    { method: 'DELETE' },
                  )
                    .then(() => onSaved(''))
                    .catch((err) => setError(definitionError(err)))
                    .finally(() => setBusy(false))
                }}
              />
            </SheetScroll>
          </Sheet>
        )}
      </SheetScroll>
    </Sheet>
  )
}
function EnginePicker({
  engines,
  value,
  onChange,
}: {
  engines: Engine[]
  value: string
  onChange: (id: string) => void
}) {
  const { t } = useLocale()
  return (
    <View style={styles.stack}>
      <Text style={styles.caption}>{t('Execution engine')}</Text>
      {engines.map((e) => (
        <Button
          key={e.id}
          label={(value === e.id ? '✓ ' : '') + e.name}
          onPress={() => onChange(e.id)}
        />
      ))}
    </View>
  )
}
const styles = StyleSheet.create({
  row: { flexDirection: 'row', alignItems: 'center', flexWrap: 'wrap', gap: 8 },
  stack: { gap: 10 },
  card: {
    padding: 16,
    borderWidth: 1,
    borderColor: line,
    borderRadius: 14,
    gap: 10,
  },
  name: { color: ink, fontWeight: '600', fontSize: 16 },
  heading: { color: ink, fontWeight: '600', fontSize: 19 },
  caption: { color: muted, fontSize: 12, lineHeight: 19 },
})

function AddDefinitionBotSheet({
  request,
  definition,
  teams,
  engines,
  initialTeamId,
  onClose,
  onAdded,
  onShowTeams,
}: {
  request: TeamRequest
  definition: BotDefinition
  teams: Team[]
  engines: Engine[]
  initialTeamId?: string
  onClose: () => void
  onAdded: (id: string) => void
  onShowTeams: () => void
}) {
  const { t } = useLocale(),
    [teamId, setTeamId] = useState(
      teams.find((row) => row.id === initialTeamId)?.id ?? teams[0]?.id ?? '',
    ),
    [name, setName] = useState(definition.name),
    [engineRef, setEngineRef] = useState(engines[0]?.id ?? ''),
    [picking, setPicking] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  useEffect(()=>{if(!engineRef&&engines[0])setEngineRef(engines[0].id)},[engines,engineRef])
  useEffect(()=>{if(!teamId&&teams[0])setTeamId(teams.find(row=>row.id===initialTeamId)?.id??teams[0].id)},[teams,teamId,initialTeamId])
  async function add() {
    setBusy(true)
    setError('')
    try {
      await addDefinedBot(request, teamId, definition, engineRef, name)
      onAdded(teamId)
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Sheet
      title={t('Add Bot')}
      onClose={() => {
        if (!busy) onClose()
      }}
    >
      <SheetScroll>
        <Text style={styles.name}>
          {definition.name} — {definition.title}
        </Text>
        <Text style={styles.caption}>{definition.identity}</Text>
        {teams.length ? (
          <>
            <Button
              label={
                t('Choose team') +
                ' · ' +
                (teams.find((team) => team.id === teamId)?.name ?? '')
              }
              onPress={() => setPicking(true)}
            >
              <ChevronDown size={16} color={ink} />
            </Button>
            <Field
              label={t('Bot name')}
              value={name}
              onChangeText={setName}
              maxLength={160}
            />
            {engines.length > 1 && (
              <EnginePicker
                engines={engines}
                value={engineRef}
                onChange={setEngineRef}
              />
            )}
            <Hint error>{t(error)}</Hint>
            <Button
              primary
              label={t('Add Bot')}
              busy={busy}
              disabled={!teamId || !engineRef || !name.trim()}
              onPress={() => void add()}
            />
          </>
        ) : (
          <>
            <Text>{t('Create a team before adding a Bot.')}</Text>
            <Button label={t('Team definitions')} onPress={onShowTeams} />
          </>
        )}
        {picking && (
          <Sheet title={t('Choose team')} onClose={() => setPicking(false)}>
            <SheetScroll>
              {teams.map((team) => (
                <Button
                  key={team.id}
                  label={team.name}
                  onPress={() => {
                    setTeamId(team.id)
                    setPicking(false)
                  }}
                />
              ))}
            </SheetScroll>
          </Sheet>
        )}
      </SheetScroll>
    </Sheet>
  )
}

const libraryStyles=StyleSheet.create({
  page:{flex:1,backgroundColor:'#fff'},chrome:{paddingHorizontal:18,paddingBottom:12,backgroundColor:'#fff'},
  header:{height:56,flexDirection:'row',alignItems:'center',justifyContent:'space-between',marginHorizontal:-7,marginBottom:5},heading:{flex:1,textAlign:'center',fontSize:21,fontWeight:'600',letterSpacing:-.4,color:ink},newButton:{backgroundColor:'#eff0f2',width:38,height:38,borderRadius:19,marginHorizontal:3},
  segment:{flexDirection:'row',padding:3,borderRadius:22,backgroundColor:'#f0f1f3',marginBottom:12},tab:{flex:1,minHeight:35,borderRadius:19,alignItems:'center',justifyContent:'center'},tabSelected:{backgroundColor:'#fff',boxShadow:'0 2px 7px rgba(23,25,28,0.07)'},tabText:{fontSize:14,fontWeight:'500',color:muted},tabTextSelected:{color:ink},
  searchRow:{flexDirection:'row',gap:9,alignItems:'center'},search:{flex:1,minWidth:0,minHeight:44,borderRadius:16,backgroundColor:'#eff0f2',paddingHorizontal:13,flexDirection:'row',alignItems:'center',gap:8},searchInput:{flex:1,minWidth:0,paddingVertical:10,fontSize:15,color:ink},filterButton:{backgroundColor:'#eff0f2',borderRadius:22},filterDot:{position:'absolute',top:9,right:9,width:5,height:5,borderRadius:3,backgroundColor:ink,borderWidth:1,borderColor:'#eff0f2'},
  list:{flex:1},listContent:{paddingHorizontal:18,paddingTop:7,width:'100%',maxWidth:620,alignSelf:'center'},summary:{flexDirection:'row',justifyContent:'space-between',alignItems:'center',paddingHorizontal:2,minHeight:34,marginBottom:4},summaryText:{fontSize:12,color:muted},feedback:{gap:10,marginVertical:12},
  card:{backgroundColor:'#f6f6f8',borderRadius:22,padding:16,gap:10},cardTop:{flexDirection:'row',alignItems:'center',gap:8},identity:{flex:1,minWidth:0,flexDirection:'row',alignItems:'center',gap:11},identityCopy:{flex:1,minWidth:0},nameLine:{flexDirection:'row',alignItems:'center',gap:6},name:{flexShrink:1,color:ink,fontSize:16,fontWeight:'600',letterSpacing:-.2},badge:{color:'#6c7077',backgroundColor:'#eaecef',overflow:'hidden',borderRadius:5,paddingHorizontal:5,paddingVertical:2,fontSize:10,lineHeight:13},role:{color:muted,fontSize:12,lineHeight:18,marginTop:3},avatar:{backgroundColor:'#eeeff1',padding:3,overflow:'hidden'},teamIcon:{width:44,height:44,borderRadius:15,backgroundColor:'#eaecef',alignItems:'center',justifyContent:'center'},description:{color:'#6b7078',fontSize:13,lineHeight:20},
  cardBottom:{flexDirection:'row',alignItems:'center',justifyContent:'space-between',gap:10,marginTop:1,minHeight:42},crew:{flexDirection:'row',alignItems:'center',gap:7,flex:1,minWidth:0,minHeight:42},avatars:{flexDirection:'row',alignItems:'center',flexShrink:1},smallAvatar:{borderWidth:2,borderColor:'#f6f6f8',borderRadius:10,overflow:'hidden'},crewLabel:{fontSize:11,color:muted,flexShrink:1},action:{minHeight:34,borderRadius:14,paddingHorizontal:12,backgroundColor:ink,flexDirection:'row',gap:4,alignItems:'center',justifyContent:'center'},secondaryAction:{backgroundColor:'#eaecef',paddingHorizontal:10},actionLabel:{color:'#fff',fontSize:12,fontWeight:'500'},more:{width:28,height:40,alignItems:'center',justifyContent:'center'},
  empty:{padding:44,alignItems:'center',gap:13},emptyTitle:{fontSize:14,color:muted,textAlign:'center'},option:{minHeight:52,flexDirection:'row',alignItems:'center',justifyContent:'space-between'},optionText:{fontSize:16,color:ink},previewIdentity:{alignItems:'center',gap:10,paddingVertical:8},previewRole:{fontSize:16,color:ink},fullDescription:{fontSize:14,lineHeight:23,color:ink},previewMember:{flexDirection:'row',alignItems:'center',gap:12,paddingVertical:4},
})
