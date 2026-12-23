import { useEffect, useState, type ReactNode } from 'react'
import { BotAvatar } from './BotAvatar'
import type { Bot, Engine, Team, TeamRequest } from './types'
import { teamPath, write } from './types'
import {
  BotFields,
  DefinitionEditor,
  DefinitionSelect,
  TeamModal,
} from './DefinitionLibrary'
import {
  copyBotDefinition,
  definitionError,
  definitionMember,
  definitionPath,
  emptyBot,
  instanceBody,
  resolveTeamDefinition,
  type BotDefinition,
  type DefinitionCatalog,
  type MemberDraft,
  type TeamDefinition,
} from './definitions'

export type SetupMode =
  | { kind: 'create' }
  | { kind: 'add'; team: Team }
  | { kind: 'bot'; team: Team; bot: Bot }
  | { kind: 'team'; team: Team }
export function TeamSetup({
  mode,
  request,
  engines,
  t,
  onClose,
  onSaved,
  extra,
}: {
  mode: SetupMode
  request: TeamRequest
  engines: Engine[]
  t: (s: string) => string
  onClose: () => void
  onSaved: (teamId?: string) => void
  extra?: ReactNode
}) {
  const [catalog, setCatalog] = useState<DefinitionCatalog>({
      bots: [],
      teams: [],
    }),
    [definition, setDefinition] = useState('')
  const [name, setName] = useState('team' in mode ? mode.team.name : ''),
    [instructions, setInstructions] = useState(
      'team' in mode ? mode.team.instructions : '',
    )
  const [members, setMembers] = useState<MemberDraft[]>([]),
    [member, setMember] = useState<MemberDraft>(() =>
      mode.kind === 'bot'
        ? { ...mode.bot }
        : { ...emptyBot(), engineRef: engines[0]?.id ?? '' },
    )
  const [defEditor, setDefEditor] = useState<{
      kind: 'bots' | 'teams'
      initial?: BotDefinition
    }>(),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  const [origin, setOrigin] = useState<string>(),
    [deleteOpen, setDeleteOpen] = useState(false),
    [deleteWorkspace, setDeleteWorkspace] = useState(false)
  useEffect(() => {
    void request<DefinitionCatalog>(definitionPath)
      .then(setCatalog)
      .catch((err) => setError(definitionError(err)))
  }, [request])
  function choose(id: string, next = catalog) {
    if (id === '__new') {
      setDefEditor({ kind: mode.kind === 'create' ? 'teams' : 'bots' })
      return
    }
    setDefinition(id)
    if (mode.kind === 'create') {
      if (!id) {
        setMembers([])
        setName('')
        setInstructions('')
        setOrigin(undefined)
        return
      }
      const row = next.teams.find((row) => row.id === id)
      if (!row) return
      setName(row.name)
      setInstructions(row.instructions)
      setMembers(resolveTeamDefinition(row, next, engines[0]?.id ?? ''))
      setOrigin(row.id)
    } else {
      const row = next.bots.find((row) => row.id === id)
      if (row) setMember(definitionMember(row, engines[0]?.id ?? ''))
    }
  }
  async function savedDefinition(row: BotDefinition | TeamDefinition) {
    try {
      const next = await request<DefinitionCatalog>(definitionPath)
      setCatalog(next)
      setDefEditor(undefined)
      if (mode.kind !== 'bot') choose(row.id, next)
    } catch (err) {
      setError(definitionError(err))
    }
  }
  async function save() {
    setBusy(true)
    setError('')
    try {
      if (mode.kind === 'create') {
        const result = await request<{ team: Team }>(
          '/v1/teams',
          write('POST', {
            name,
            instructions,
            originDefinitionId: origin,
            bots: members.map(instanceBody),
          }),
        )
        onSaved(result.team.id)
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
  async function remove() {
    if (!('team' in mode)) return
    setBusy(true)
    setError('')
    try {
      await request(
        teamPath(mode.team.id) + '?deleteWorkspace=' + deleteWorkspace,
        { method: 'DELETE' },
      )
      onSaved('')
    } catch (err) {
      setError(definitionError(err))
      setDeleteOpen(false)
    } finally {
      setBusy(false)
    }
  }
  const title =
    mode.kind === 'create'
      ? 'Create team'
      : mode.kind === 'team'
        ? 'Manage team'
        : mode.kind === 'add'
          ? 'Add member'
          : 'Edit Bot'
  return (
    <TeamModal title={t(title)} close={onClose} busy={busy}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {(mode.kind === 'create' || mode.kind === 'add') && (
          <label>
            {t(mode.kind === 'create' ? 'Team definition' : 'Bot definition')}
            <DefinitionSelect
              kind={mode.kind === 'create' ? 'teams' : 'bots'}
              catalog={catalog}
              t={t}
              value={definition}
              allowBlank={mode.kind === 'create'}
              onChange={choose}
            />
          </label>
        )}
        {mode.kind === 'create' || mode.kind === 'team' ? (
          <>
            <label>
              {t('Team name')}
              <input
                required
                maxLength={160}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            <label>
              {t('Team instructions')}
              <textarea
                aria-label={t('Team instructions')}
                rows={4}
                maxLength={65536}
                value={instructions}
                onChange={(e) => setInstructions(e.target.value)}
              />
            </label>
            {mode.kind === 'create' && (
              <>
                <h3>{t('Members')}</h3>
                {members.map((b, i) => (
                  <details key={i} className="definition-member-preview">
                    <summary>
                      <BotAvatar bot={b} />
                      {b.name} — {b.title}
                    </summary>
                    <BotFields
                      value={b}
                      t={t}
                      onChange={(value) =>
                        setMembers(
                          members.map((row, index) =>
                            index === i ? { ...row, ...value } : row,
                          ),
                        )
                      }
                    />
                    <EngineSelect
                      value={b.engineRef}
                      engines={engines}
                      t={t}
                      onChange={(value) =>
                        setMembers(
                          members.map((row, index) =>
                            index === i ? { ...row, engineRef: value } : row,
                          ),
                        )
                      }
                    />
                    <button
                      type="button"
                      onClick={() =>
                        setMembers(members.filter((_, index) => index !== i))
                      }
                    >
                      {t('Remove member')}
                    </button>
                  </details>
                ))}
                <DefinitionSelect
                  kind="bots"
                  catalog={catalog}
                  value=""
                  t={t}
                  onChange={(id) => {
                    if (id === '__new') {
                      setDefEditor({ kind: 'bots' })
                      return
                    }
                    const b = catalog.bots.find((row) => row.id === id)
                    if (b && members.length < 32)
                      setMembers([
                        ...members,
                        definitionMember(b, engines[0]?.id ?? ''),
                      ])
                  }}
                />
                <p className="teams-muted">
                  {t('These changes apply to this team only.')}
                </p>
              </>
            )}
          </>
        ) : (
          <>
            <BotFields
              value={member}
              onChange={(value) => setMember({ ...member, ...value })}
              t={t}
            />
            <EngineSelect
              value={member.engineRef}
              onChange={(value) => setMember({ ...member, engineRef: value })}
              engines={engines}
              t={t}
            />
            {mode.kind === 'bot' && (
              <button
                type="button"
                onClick={() =>
                  setDefEditor({
                    kind: 'bots',
                    initial: { ...copyBotDefinition(member as Bot), id: '' },
                  })
                }
              >
                {t('Save as Bot definition')}
              </button>
            )}
            {extra}
          </>
        )}
        {error && (
          <p className="teams-error" role="alert">
            {t(error)}
          </p>
        )}
        <button
          className="teams-primary"
          disabled={busy || (mode.kind === 'add' && !engines.length)}
        >
          {t(
            busy
              ? 'Saving…'
              : mode.kind === 'create'
                ? 'Create team'
                : mode.kind === 'add'
                  ? 'Add member'
                  : 'Save',
          )}
        </button>
        {mode.kind === 'team' && (
          <button
            type="button"
            className="team-danger"
            disabled={busy}
            onClick={() => setDeleteOpen(true)}
          >
            {t('Delete team')}
          </button>
        )}
      </form>
      {defEditor && (
        <DefinitionEditor
          request={request}
          t={t}
          catalog={catalog}
          kind={defEditor.kind}
          initial={defEditor.initial}
          nested
          onClose={() => setDefEditor(undefined)}
          onSaved={(row) => {
            if (mode.kind === 'create' && 'identity' in row) {
              void request<DefinitionCatalog>(definitionPath)
                .then((next) => {
                  setCatalog(next)
                  setMembers((old) => [
                    ...old,
                    definitionMember(row, engines[0]?.id ?? ''),
                  ])
                  setDefEditor(undefined)
                })
                .catch((err) => setError(definitionError(err)))
            } else void savedDefinition(row)
          }}
        />
      )}
      {deleteOpen && (
        <TeamModal
          title={t('Delete team')}
          close={() => setDeleteOpen(false)}
          busy={busy}
        >
          <p>{name}</p>
          <p>
            {t(
              'This removes the team and its group, private chats and execution sessions. Definitions are kept.',
            )}
          </p>
          <label className="definition-checkbox">
            <input
              type="checkbox"
              checked={deleteWorkspace}
              onChange={(e) => setDeleteWorkspace(e.target.checked)}
            />
            {t('Also delete files in the shared workspace')}
          </label>
          <button
            className="teams-primary team-danger"
            disabled={busy}
            onClick={() => void remove()}
          >
            {t('Delete team')}
          </button>
        </TeamModal>
      )}
    </TeamModal>
  )
}
function EngineSelect({
  value,
  onChange,
  engines,
  t,
}: {
  value: string
  onChange: (id: string) => void
  engines: Engine[]
  t: (s: string) => string
}) {
  return (
    <label>
      {t('Execution engine')}
      <select required value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="" disabled>
          {t('Choose an engine')}
        </option>
        {engines.map((row) => (
          <option key={row.id} value={row.id}>
            {row.name}
          </option>
        ))}
      </select>
    </label>
  )
}
