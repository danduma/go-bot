import { LookField } from '../bots/LookPicker'
import { botLook, defaultLook, keepLook } from '../bots/looks'
import { encode } from '../bots/bits'
import { BotAvatar } from './BotAvatar'
import { useEffect, useState, type ReactNode } from 'react'
import { ArrowLeft, Edit3, Plus, Trash2, X } from 'lucide-react'
import type { TeamRequest, Team, Engine } from './types'
import {
  botReferences,
  createDefinedTeam,
  addDefinedBot,
  definitionError,
  definitionPath,
  emptyBot,
  emptyTeamDefinition,
  isBuiltin,
  saveBotDefinition,
  saveTeamDefinition,
  type BotDefinition,
  type BotDraft,
  type DefinitionCatalog,
  type TeamDefinition,
  type TeamDefinitionDraft,
} from './definitions'

type Common = { request: TeamRequest; t: (text: string) => string }
export function BotFields({
  value,
  onChange,
  t,
}: {
  value: BotDraft
  onChange: (value: BotDraft) => void
  t: Common['t']
}) {
  return (
    <>
      <label>
        {t('Bot name')}
        <input
          required
          maxLength={160}
          value={value.name}
          onChange={(e) => onChange({ ...value, name: e.target.value })}
        />
      </label>
      <label>
        {t('Title')}
        <input
          required
          maxLength={160}
          placeholder={t('For example: Backend engineer')}
          value={value.title}
          onChange={(e) => onChange({ ...value, title: e.target.value })}
        />
      </label>
      <LookField
        look={botLook(value)}
        initial={defaultLook(value)}
        onChange={(look) =>
          onChange({ ...value, avatarId: look && encode(look) })
        }
        t={t}
      />
      <label>
        {t('Identity')}
        <textarea
          aria-label={t('Identity')}
          required
          rows={6}
          maxLength={65536}
          value={value.identity}
          onChange={(e) => onChange({ ...value, identity: e.target.value })}
          placeholder={t('Describe who this Bot is and how it should help.')}
        />
      </label>
    </>
  )
}
export function DefinitionSelect({
  kind,
  catalog,
  value,
  onChange,
  t,
  allowBlank = false,
}: {
  kind: 'bots' | 'teams'
  catalog: DefinitionCatalog
  value: string
  onChange: (id: string) => void
  t: Common['t']
  allowBlank?: boolean
}) {
  return (
    <select
      aria-label={t(kind === 'bots' ? 'Bot definition' : 'Team definition')}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">
        {t(allowBlank ? 'Blank team' : 'Choose a definition')}
      </option>
      {[true, false].map((built) => (
        <optgroup key={String(built)} label={t(built ? 'Built-in' : 'Custom')}>
          {catalog[kind]
            .filter((row) => isBuiltin(row.id) === built)
            .map((row) => (
              <option value={row.id} key={row.id}>
                {row.name}
                {'title' in row ? ' — ' + row.title : ''}
              </option>
            ))}
        </optgroup>
      ))}
      <option value="__new">
        ＋ {t(kind === 'bots' ? 'New Bot definition' : 'New Team definition')}
      </option>
    </select>
  )
}
export function TeamModal({
  title,
  close,
  busy,
  children,
}: {
  title: string
  close: () => void
  busy?: boolean
  children: ReactNode
}) {
  return (
    <div
      className="teams-modal-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget && !busy) close()
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && !busy) {
          e.stopPropagation()
          close()
        }
        if (e.key === 'Tab') {
          const controls = [
            ...e.currentTarget.querySelectorAll<HTMLElement>(
              'button:not(:disabled),input:not(:disabled),textarea:not(:disabled),select:not(:disabled)',
            ),
          ].filter((node) => node.getClientRects().length)
          const first = controls[0],
            last = controls.at(-1)
          if (e.shiftKey && document.activeElement === first) {
            e.preventDefault()
            last?.focus()
          } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault()
            first?.focus()
          }
        }
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className="teams-modal team-definition-modal"
      >
        <header>
          <h2>{title}</h2>
          <button
            type="button"
            className="icon-button"
            autoFocus
            disabled={busy}
            aria-label="Close"
            onClick={close}
          >
            <X size={18} />
          </button>
        </header>
        {children}
      </div>
    </div>
  )
}
export function DefinitionEditor({
  request,
  t,
  catalog,
  initial,
  kind,
  onClose,
  onSaved,
  nested = false,
}: Common & {
  catalog: DefinitionCatalog
  initial?: BotDefinition | TeamDefinition
  kind: 'bots' | 'teams'
  onClose: () => void
  onSaved: (row: BotDefinition | TeamDefinition) => void
  nested?: boolean
}) {
  const [bot, setBot] = useState<BotDraft>(() =>
    initial && 'identity' in initial ? { ...initial } : emptyBot(),
  )
  const [team, setTeam] = useState<TeamDefinitionDraft>(() =>
    initial && 'botDefinitionIds' in initial
      ? { ...initial, newBots: [] }
      : emptyTeamDefinition(),
  )
  const [newBot, setNewBot] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  const available = { ...catalog, bots: [...catalog.bots, ...team.newBots] }
  const refs = bot.id ? botReferences(catalog, bot.id) : []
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
    <TeamModal
      title={t(
        initial?.id
          ? 'Edit definition'
          : kind === 'bots'
            ? 'New Bot definition'
            : 'New Team definition',
      )}
      close={onClose}
      busy={busy}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {kind === 'bots' ? (
          <>
            <BotFields value={bot} onChange={setBot} t={t} />
            {refs.length > 0 && (
              <p className="teams-muted">
                {t('Used by Team definitions')}:{' '}
                {refs.map((row) => row.name).join(', ')}.{' '}
                {t('Changes apply to future teams only.')}
              </p>
            )}
          </>
        ) : (
          <>
            <label>
              {t('Team name')}
              <input
                required
                maxLength={160}
                value={team.name}
                onChange={(e) => setTeam({ ...team, name: e.target.value })}
              />
            </label>
            <label>
              {t('Team instructions')}
              <textarea
                aria-label={t('Team instructions')}
                rows={4}
                maxLength={65536}
                value={team.instructions}
                onChange={(e) =>
                  setTeam({ ...team, instructions: e.target.value })
                }
              />
            </label>
            <h3>{t('Members')}</h3>
            <div className="definition-member-list">
              {team.botDefinitionIds.map((id, index) => {
                const member = available.bots.find((row) => row.id === id)
                return (
                  <div key={index}>
                    {member && <BotAvatar bot={member} />}
                    <span>
                      <strong>{member?.name}</strong>
                      <small>{member?.title}</small>
                    </span>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={t('Remove member')}
                      onClick={() =>
                        setTeam({
                          ...team,
                          botDefinitionIds: team.botDefinitionIds.filter(
                            (_, i) => i !== index,
                          ),
                        })
                      }
                    >
                      <X size={15} />
                    </button>
                  </div>
                )
              })}
            </div>
            <DefinitionSelect
              kind="bots"
              catalog={available}
              value=""
              t={t}
              onChange={(id) => {
                if (id === '__new') setNewBot(true)
                else if (id && team.botDefinitionIds.length < 32)
                  setTeam({
                    ...team,
                    botDefinitionIds: [...team.botDefinitionIds, id],
                  })
              }}
            />
            <p className="teams-muted">
              {t(
                'Member definitions are referenced. Existing teams stay independent.',
              )}
            </p>
          </>
        )}
        {error && (
          <p className="teams-error" role="alert">
            {t(error)}
          </p>
        )}
        <button className="teams-primary" disabled={busy}>
          {t(busy ? 'Saving…' : nested ? 'Save and select' : 'Save definition')}
        </button>
      </form>
      {newBot && (
        <LocalBotEditor
          t={t}
          onClose={() => setNewBot(false)}
          onSave={(b) => {
            const row = { ...keepLook(b), id: 'user:' + draftUUID() }
            setTeam({
              ...team,
              botDefinitionIds: [...team.botDefinitionIds, row.id],
              newBots: [...team.newBots, row],
            })
            setNewBot(false)
          }}
        />
      )}
    </TeamModal>
  )
}
function LocalBotEditor({
  t,
  onClose,
  onSave,
}: {
  t: Common['t']
  onClose: () => void
  onSave: (b: BotDraft) => void
}) {
  const [bot, setBot] = useState(emptyBot)
  return (
    <TeamModal title={t('New Bot definition')} close={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          onSave(bot)
        }}
      >
        <BotFields value={bot} onChange={setBot} t={t} />
        <p className="teams-muted">
          {t('This definition is saved together with the Team definition.')}
        </p>
        <button className="teams-primary">{t('Add to Team definition')}</button>
      </form>
    </TeamModal>
  )
}
export function DefinitionLibrary({
  request,
  t,
  onBack,
  teams,
  engines,
  onOpenTeam,
  initialTeamId,
}: Common & {
  onBack: () => void
  teams: Team[]
  engines: Engine[]
  onOpenTeam: (id: string) => void
  initialTeamId?: string
}) {
  const [catalog, setCatalog] = useState<DefinitionCatalog>({
      bots: [],
      teams: [],
    }),
    [kind, setKind] = useState<'bots' | 'teams'>('teams')
  const [filter, setFilter] = useState(''),
    [search, setSearch] = useState(''),
    [error, setError] = useState('')
  const [editor, setEditor] = useState<{
      initial?: BotDefinition | TeamDefinition
    }>(),
    [deleting, setDeleting] = useState<BotDefinition | TeamDefinition>(),
    [busy, setBusy] = useState(false),
    [loading, setLoading] = useState(true)
  const [adding, setAdding] = useState<BotDefinition>(),
    [chosenEngine, setEngineRef] = useState('')
  // The models may arrive after this page has opened.
  const engineRef = chosenEngine || engines[0]?.id || ''
  async function create(row: TeamDefinition) {
    setBusy(true)
    setError('')
    try {
      const result = await createDefinedTeam(request, row, catalog, engineRef)
      onOpenTeam(result.team.id)
    } catch (err) {
      setError(definitionError(err))
    } finally {
      setBusy(false)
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
  async function remove() {
    if (!deleting) return
    setBusy(true)
    try {
      await request(
        definitionPath + '/' + kind + '/' + encodeURIComponent(deleting.id),
        { method: 'DELETE' },
      )
      setDeleting(undefined)
      await load()
    } catch (err) {
      setError(definitionError(err))
      setDeleting(undefined)
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="team-definition-library">
      <header>
        <button
          className="icon-button"
          aria-label={t('Back to team')}
          onClick={onBack}
        >
          <ArrowLeft size={20} />
        </button>
        <h1>{t('Definitions')}</h1>
        <button className="teams-primary" onClick={() => setEditor({})}>
          <Plus size={16} />
          {t(kind === 'bots' ? 'New Bot definition' : 'New Team definition')}
        </button>
      </header>
      <nav>
        {(['teams', 'bots'] as const).map((key) => (
          <button
            className={kind === key ? 'selected' : ''}
            key={key}
            onClick={() => setKind(key)}
          >
            {t(key === 'bots' ? 'Bot definitions' : 'Team definitions')}
          </button>
        ))}
      </nav>
      <div className="definition-filters">
        <input
          aria-label={t('Search definitions')}
          placeholder={t('Search definitions')}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <select
          aria-label={t('Source')}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        >
          <option value="">{t('All definitions')}</option>
          <option value="builtin">{t('Built-in')}</option>
          <option value="user">{t('Custom')}</option>
        </select>
      </div>
      {error && (
        <p role="alert" className="teams-error">
          {t(error)}
        </p>
      )}
      {engines.length > 1 && (
        <label className="definition-engine">
          {t('Execution engine')}
          <select
            value={engineRef}
            onChange={(e) => setEngineRef(e.target.value)}
          >
            {engines.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </label>
      )}
      {loading && (
        <p role="status" className="teams-muted">
          {t('Loading…')}
        </p>
      )}
      <div className="definition-grid">
        {catalog[kind]
          .filter(
            (row) =>
              (!filter || row.id.startsWith(filter + ':')) &&
              (
                row.name +
                ('title' in row ? row.title + row.identity : row.instructions)
              )
                .toLowerCase()
                .includes(search.toLowerCase()),
          )
          .map((row) => (
            <article key={row.id}>
              <small>{t(isBuiltin(row.id) ? 'Built-in' : 'Custom')}</small>
              {'title' in row && <BotAvatar bot={row} size={72} />}
              <h2>{row.name}</h2>
              {'title' in row ? (
                <>
                  <h3>{row.title}</h3>
                  <p>{row.identity}</p>
                </>
              ) : (
                <>
                  <p>{row.instructions}</p>
                  <div className="definition-chips">
                    {row.botDefinitionIds.map((id, i) => {
                      const member = catalog.bots.find((b) => b.id === id)
                      return (
                        <span key={i}>
                          {member && <BotAvatar bot={member} size={30} />}
                          {member?.title}
                        </span>
                      )
                    })}
                  </div>
                </>
              )}
              <footer>
                {'identity' in row ? (
                  <button disabled={busy} onClick={() => setAdding(row)}>
                    <Plus size={14} />
                    {t('Add Bot')}
                  </button>
                ) : (
                  <button
                    disabled={busy || !engineRef}
                    onClick={() => void create(row)}
                  >
                    <Plus size={14} />
                    {t('Create team')}
                  </button>
                )}
                {!isBuiltin(row.id) && (
                  <>
                    <button onClick={() => setEditor({ initial: row })}>
                      <Edit3 size={14} />
                      {t('Edit')}
                    </button>
                    <button onClick={() => setDeleting(row)}>
                      <Trash2 size={14} />
                      {t('Delete')}
                    </button>
                  </>
                )}
              </footer>
            </article>
          ))}
      </div>
      {adding && (
        <AddDefinitionBot
          request={request}
          t={t}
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
        <DefinitionEditor
          request={request}
          t={t}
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
        <TeamModal
          title={t('Delete definition')}
          close={() => setDeleting(undefined)}
          busy={busy}
        >
          <p>{deleting.name}</p>
          <p>{t('Existing teams will not be changed.')}</p>
          <button
            className="teams-primary"
            disabled={busy}
            onClick={() => void remove()}
          >
            {t('Delete')}
          </button>
        </TeamModal>
      )}
    </section>
  )
}

// getRandomValues also works when a self-hosted UI uses an HTTP origin where
// randomUUID is unavailable. These IDs identify drafts, never credentials.
function draftUUID() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  const hex = [...bytes]
    .map((value) => value.toString(16).padStart(2, '0'))
    .join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

function AddDefinitionBot({
  request,
  t,
  definition,
  teams,
  engines,
  initialTeamId,
  onClose,
  onAdded,
  onShowTeams,
}: Common & {
  definition: BotDefinition
  teams: Team[]
  engines: Engine[]
  initialTeamId?: string
  onClose: () => void
  onAdded: (id: string) => void
  onShowTeams: () => void
}) {
  const [teamId, setTeamId] = useState(
      teams.find((row) => row.id === initialTeamId)?.id ?? teams[0]?.id ?? '',
    ),
    [name, setName] = useState(definition.name),
    [chosenEngine, setEngineRef] = useState(''),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  const engineRef = chosenEngine || engines[0]?.id || ''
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
    <TeamModal title={t('Add Bot')} close={onClose} busy={busy}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void add()
        }}
      >
        <h3>
          {definition.name} — {definition.title}
        </h3>
        <p className="teams-muted">{definition.identity}</p>
        {teams.length ? (
          <>
            <label>
              {t('Choose team')}
              <select
                required
                value={teamId}
                onChange={(e) => setTeamId(e.target.value)}
              >
                {teams.map((team) => (
                  <option key={team.id} value={team.id}>
                    {team.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              {t('Bot name')}
              <input
                required
                maxLength={160}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            {engines.length > 1 && (
              <label>
                {t('Execution engine')}
                <select
                  required
                  value={engineRef}
                  onChange={(e) => setEngineRef(e.target.value)}
                >
                  {engines.map((engine) => (
                    <option key={engine.id} value={engine.id}>
                      {engine.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {error && (
              <p className="teams-error" role="alert">
                {t(error)}
              </p>
            )}
            <button className="teams-primary" disabled={busy || !engineRef}>
              {t(busy ? 'Adding…' : 'Add Bot')}
            </button>
          </>
        ) : (
          <>
            <p>{t('Create a team before adding a Bot.')}</p>
            <button type="button" onClick={onShowTeams}>
              {t('Team definitions')}
            </button>
          </>
        )}
      </form>
    </TeamModal>
  )
}
