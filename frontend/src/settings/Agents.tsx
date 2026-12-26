import { useEffect, useId, useState } from 'react'
import { ArrowDown, ArrowUp, Plus } from 'lucide-react'
import { APIError } from '../api/controller'
import type { AgentCLI, AgentQuota } from '../api/agentCalls'
import { signInEnded } from '../agents/AgentsManager'
import { accountState, cliNames, resetTime, windowName } from '../agents/text'
import { useAccount, useAccounts, useAgents, useTasks } from '../agents/useAgents'
import { useLocale } from '../locale'
import { AgentSignInDialog, CLIChoices, useBeginSignIn, type SignInStep } from './AgentSignIn'
import { RemoveButton, Row, useChange } from './Connections'
import './connections.css'
import './agents.css'

/** The accounts of the coding agents. `focus` opens one of them, which the bell leads to. It is a new
 *  object each time, so that the bell also opens an account whose details were closed since. */
export function Agents({ focus }: { focus?: { id: string } }) {
  const { t } = useLocale(), manager = useAgents()!, { loaded, problem, clis, accounts } = useAccounts()
  const [open, setOpen] = useState(focus?.id), [step, setStep] = useState<SignInStep>()
  const begin = useBeginSignIn(setStep)
  useEffect(() => { if (focus) setOpen(focus.id) }, [focus])
  const groups = [...new Set([...clis.map(cli => cli.id), ...accounts.map(row => row.cli)])].filter(id => accounts.some(row => row.cli === id))
  const own = accounts.filter(row => row.source === 'signed-in')
  const keysReady = accounts.some(row => row.source === 'kami-settings' && row.ready)
  function add() {
    // Closing the dialog did not end the sign-in of a new account, so this returns to it.
    const waiting = accounts.map(row => manager.account(row.id)).filter(account => account?.signIn && !signInEnded(account.signIn) && !account.account.login).at(-1)
    setStep(waiting ? { step: 'attempt', id: waiting.signIn!.id } : { step: 'choose' })
  }
  return <div className="provider-settings">
    <div className="provider-settings-intro agent-intro"><div>
      <h2 className="settings-section-title">{t('Agents')}</h2>
      <p className="model-muted">{t('For bigger work, Kami gives tasks to these coding agents. It tries their accounts in the order of their numbers.')}</p>
    </div>{own.length > 0 && <button type="button" className="account-submit" onClick={add}><Plus size={16} aria-hidden="true" /> {t('Add account')}</button>}</div>
    {problem && <p className="account-error" role="alert">{t(problem === 'unavailable' ? 'This Host cannot run agents.' : 'Could not load the agents.')} <button type="button" className="text-button" onClick={() => { void manager.refresh() }}>{t('Retry')}</button></p>}
    {!loaded && !problem && <p role="status">{t('Loading agents…')}</p>}
    {loaded && !own.length && <section className="agent-empty">
      <p>{keysReady ? t('OpenCode is ready with your API key') : t('Kami needs at least one agent to do bigger work')}</p>
      <CLIChoices busy={begin.busy} onChoose={cli => begin.choose(cli)} />
      {begin.error && <p className="account-error" role="alert">{begin.error}</p>}
    </section>}
    {groups.map(id => {
      const cli = clis.find(cli => cli.id === id), name = cli?.name ?? cliNames[id] ?? id
      return <section key={id} aria-label={name}>
        <h3 className="connection-heading">{name}</h3>
        <ul className="provider-list">{accounts.map((row, index) => row.cli === id && <Account key={row.id} id={row.id} cli={cli} place={index + 1} last={index === accounts.length - 1}
          expanded={open === row.id} onToggle={() => setOpen(open === row.id ? undefined : row.id)} onStep={setStep} />)}</ul>
      </section>
    })}
    {step && <AgentSignInDialog step={step} onStep={setStep} onClose={() => setStep(undefined)} />}
  </div>
}

function Account({ id, cli, place, last, expanded, onToggle, onStep }: { id: string; cli?: AgentCLI; place: number; last: boolean; expanded: boolean; onToggle: () => void; onStep: (step: SignInStep) => void }) {
  const { t, language } = useLocale(), manager = useAgents()!, account = useAccount(id), running = useTasks().rows.filter(row => row.accounts.includes(id)).length
  const { busy, error, change } = useChange(() => {}), begin = useBeginSignIn(onStep)
  if (!account) return null
  const { account: { name, login, enabled, source }, signIn, quota } = account
  const signingIn = signIn && !signInEnded(signIn), own = source === 'signed-in'
  const text = [login?.plan || quota.plan, accountState(account, t, language), running > 0 && t('Tasks running: {count}', { count: running })].filter(Boolean).join(' · ')
  return <li className={enabled ? 'provider-row' : 'provider-row agent-off'}>
    <Row title={place + '. ' + name} text={text} expanded={expanded} label={t('Details of {name}', { name })} action={t('Details')} onToggle={onToggle}>
      {signingIn ? <button type="button" className="model-secondary" onClick={() => onStep({ step: 'attempt', id: signIn.id })}>{t('Continue sign-in')}</button>
        : !account.signedIn && own && <button type="button" className="model-secondary" disabled={begin.busy} onClick={() => begin.again(account)}>{t('Sign in')}</button>}
      <span className="agent-order">
        <button type="button" className="icon-button" disabled={place === 1} aria-label={t('Move {name} up', { name })} title={t('Move up')} onClick={() => { void change(() => manager.move(id, -1)) }}><ArrowUp size={15} /></button>
        <button type="button" className="icon-button" disabled={last} aria-label={t('Move {name} down', { name })} title={t('Move down')} onClick={() => { void change(() => manager.move(id, 1)) }}><ArrowDown size={15} /></button>
      </span>
    </Row>
    {account.signedIn && <Quota quota={quota} name={name} paid={account.account.cli === 'opencode'} />}
    {(error || begin.error) && <p className="account-error" role="alert">{error || begin.error}</p>}
    {expanded && <AccountDetails id={id} cli={cli} busy={busy} change={change} onSignIn={own && account.signedIn && !signingIn ? () => begin.again(account) : undefined} />}
  </li>
}

function Quota({ quota, name, paid }: { quota: AgentQuota; name: string; paid: boolean }) {
  const { t, language } = useLocale()
  if (!quota.known || !quota.windows?.length) return <p className="agent-quota-unknown">{t(paid ? 'Pay as you go' : 'Usage is not known yet')}</p>
  return <dl className="agent-quota">{quota.windows.map(window => {
    const label = windowName(window.name, t), used = Math.round(Math.min(100, Math.max(0, window.usedPercent)))
    return <div key={window.name}><dt>{label}</dt>
      <dd><span className="agent-bar" role="meter" aria-label={name + ' · ' + label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={used}><span className={used >= 90 ? 'is-high' : undefined} style={{ width: used + '%' }} /></span>
        <small>{t('{percent}% used', { percent: used })}{window.resetsAt && <> · {t('resets {time}', { time: resetTime(window.resetsAt, language) })}</>}</small></dd></div>
  })}</dl>
}

function AccountDetails({ id, cli, busy, change, onSignIn }: { id: string; cli?: AgentCLI; busy: boolean; change: (work: () => Promise<unknown>) => Promise<boolean>; onSignIn?: () => void }) {
  const { t } = useLocale(), manager = useAgents()!, account = useAccount(id)!, field = useId()
  const { name, note = '', enabled, source, login } = account.account, own = source === 'signed-in'
  const [text, setText] = useState({ name, note }), [inUse, setInUse] = useState(false)
  useEffect(() => { setText({ name, note }) }, [name, note])
  // The Host asks the CLI only if its last answer is old. Without one the row says what is known.
  useEffect(() => { if (account.signedIn) void manager.refreshQuota(id).catch(() => {}) }, [manager, id, account.signedIn])
  const remove = (stop: boolean) => change(async () => {
    try { await manager.removeAccount(id, stop) }
    catch (error) { if (!stop && error instanceof APIError && error.message === 'account_in_use') { setInUse(true); return } throw error }
  })
  return <div className="model-form provider-form">
    <form onSubmit={event => { event.preventDefault(); void change(() => manager.editAccount(id, { name: text.name.trim(), note: text.note.trim() })) }}><fieldset disabled={busy}>
      <label htmlFor={field + 'name'}>{t('Name')}<input id={field + 'name'} value={text.name} required maxLength={60} onChange={event => setText({ ...text, name: event.target.value })} /></label>
      <label htmlFor={field + 'note'}>{t('When to use it')}<textarea id={field + 'note'} value={text.note} rows={2} maxLength={500} onChange={event => setText({ ...text, note: event.target.value })} /><small>{t('Kami reads this when it chooses an agent.')}</small></label>
      {(text.name.trim() !== name || text.note.trim() !== note) && <button type="submit" className="account-submit" disabled={!text.name.trim()}>{t('Save')}</button>}
    </fieldset></form>
    <dl className="agent-facts">
      {login?.name && <><dt>{t('Signed in as')}</dt><dd>{login.name}</dd></>}
      <dt>{t('Models')}</dt><dd>{account.models.length ? account.models.map(model => model.name || model.id).join(', ') : t('Not known yet')}</dd>
      <dt>{t('Version')}</dt><dd>{cli?.installing ? t('Installing {name}…', { name: cli.name }) : cli?.version || t('Not installed yet')}</dd>
    </dl>
    {account.quotaError && <p className="model-muted">{t('Usage could not be read:')} {account.quotaError}</p>}
    {!own && <p className="model-muted">{t('This account uses the API keys from Settings, under Models. Change them there.')}</p>}
    <div className="model-settings-actions">
      {onSignIn && <button type="button" className="model-secondary" disabled={busy} onClick={onSignIn}>{t('Sign in again')}</button>}
      <button type="button" className="model-secondary" disabled={busy} onClick={() => { void change(() => manager.editAccount(id, { enabled: !enabled })) }}>{t(enabled ? 'Turn off' : 'Turn on')}</button>
      {own && (inUse ? <div className="connection-confirm" role="alert"><p>{t('Tasks are working on this account. Removing it stops them.')}</p>
        <button type="button" className="model-secondary danger" disabled={busy} onClick={() => { void remove(true) }}>{t('Stop them and remove')}</button>
        <button type="button" className="model-secondary" onClick={() => setInUse(false)}>{t('Cancel')}</button></div>
        : <RemoveButton busy={busy} warning={t('Kami signs out of this account and forgets it. The account itself stays as it is.')} onRemove={() => { void remove(false) }} />)}
    </div>
  </div>
}
