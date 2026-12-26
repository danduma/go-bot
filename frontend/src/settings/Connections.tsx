import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Check, ChevronDown, ExternalLink, RefreshCw } from 'lucide-react'
import { accessLabels, connectionsAPI, methodLabels, type Connection, type ConnectionAccess, type ConnectionField, type ConnectionInput, type ConnectionMethod, type Connections as Data, type ConnectionService } from '../api/connections'
import { authorizationAPI, mcpAuthorizationAPI } from '../api/extensions'
import type { TranscriptCache } from '../chat/transcriptCache'
import { AuthorizationDialog } from '../extensions/Authorizations'
import { authorizationURL, useAuthorization } from '../extensions/useAuthorization'
import { accountName, permissionHints, toggled } from '../connections/permissions'
import { permissionText } from '../connections/permissionText'
import { useLocale } from '../locale'
import { reason } from './reason'
import './connections.css'

/** Reads a settings page now and every few seconds, because its state changes on the Host. */
export function usePolled<T>(load: (signal: AbortSignal) => Promise<T>) {
  const [data, setData] = useState<T>(), [failed, setFailed] = useState(false), [version, setVersion] = useState(0)
  useEffect(() => {
    const call = new AbortController()
    let timer: number | undefined
    const run = async () => {
      if (!document.hidden) {
        try { const next = await load(call.signal); if (!call.signal.aborted) { setData(next); setFailed(false) } }
        catch { if (!call.signal.aborted) setFailed(true) }
      }
      if (!call.signal.aborted) timer = window.setTimeout(() => { void run() }, 4000)
    }
    void run()
    return () => { call.abort(); window.clearTimeout(timer) }
  }, [load, version])
  return { data, failed, reload: useCallback(() => setVersion(value => value + 1), []) }
}

/** Runs one change at a time and keeps its error. */
export function useChange(reload: () => void) {
  const { t } = useLocale()
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  const alive = useRef(true)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  async function change(work: () => Promise<unknown>) {
    setBusy(true); setError('')
    try { await work(); return true }
    catch (failure) { if (alive.current) setError(reason(failure, t('Could not save the change. Try again.'))); return false }
    finally { if (alive.current) setBusy(false); reload() }
  }
  return { busy, error, change }
}

export function Steps({ steps, help, children }: { steps: string[]; help?: string; children?: ReactNode }) {
  const { t } = useLocale()
  return <div className="connection-steps">
    <ol>{steps.map(step => <li key={step}>{t(step)}</li>)}</ol>
    {children}
    {help && <a className="provider-doc-link" href={help} target="_blank" rel="noreferrer">{t('Open the setup page')}<ExternalLink size={13} aria-hidden="true" /></a>}
  </div>
}

/** Asks once more before something is deleted. */
export function RemoveButton({ busy, warning, onRemove }: { busy: boolean; warning: string; onRemove: () => void }) {
  const { t } = useLocale(), [asking, setAsking] = useState(false)
  if (!asking) return <button type="button" className="model-secondary danger" disabled={busy} onClick={() => setAsking(true)}>{t('Remove')}</button>
  return <div className="connection-confirm" role="alert"><p>{warning}</p>
    <button type="button" className="model-secondary danger" disabled={busy} onClick={onRemove}>{t('Remove')}</button>
    <button type="button" className="model-secondary" autoFocus onClick={() => setAsking(false)}>{t('Cancel')}</button>
  </div>
}

/** The services that have a mailbox, under the name people look for. */
const mailServices: Record<string, string> = { google: 'Gmail', microsoft: 'Outlook', imap: '', pop3: '' }

/** With `mail` only the mailboxes are shown, and `onAll` leads to the rest. */
export function Connections({ userId, cache, mail = false, onAll }: { userId: string; cache: TranscriptCache; mail?: boolean; onAll?: () => void }) {
  const { t } = useLocale()
  const api = useMemo(() => connectionsAPI(userId), [userId])
  const { data, failed, reload } = usePolled(useCallback((signal: AbortSignal) => api.list(signal), [api]))
  const authorization = useAuthorization(useMemo(() => authorizationAPI(userId), [userId]), cache)
  const [open, setOpen] = useState<string>(), [adding, setAdding] = useState<string>()
  // An unfinished sign-in is continued, because only one can run for each account.
  const signIn = (id: string) => {
    const entry = authorization.entries.find(entry => entry.key === 'connector/' + id)
    void (entry?.inFlight && entry.attemptId ? authorization.open(entry.attemptId) : authorization.start('connector/' + id, 'browser'))
  }
  const signedIn = authorization.attempt?.status === 'authorized'
  useEffect(() => { if (signedIn) reload() }, [signedIn, reload])

  const connected = data?.connections.filter(connection => !mail || connection.service in mailServices) ?? []
  const list = (services: ConnectionService[]) => <ul className="provider-list">
    {services.map(service => {
      const name = mail && mailServices[service.id] || t(service.name)
      return <li className="provider-row" key={service.id}>
        <Row title={name} text={t(service.about)} expanded={adding === service.id} label={t('Set up {name}', { name })} action={t('Set up')} onToggle={() => setAdding(adding === service.id ? undefined : service.id)} />
        {adding === service.id && <AddService user={userId} service={service} redirect={data!.redirect} reload={reload} onAdded={connection => {
          setAdding(undefined); setOpen(connection.method === 'signin' ? connection.id : undefined)
          if (connection.method === 'app') signIn(connection.id)
        }} />}
      </li>
    })}
  </ul>

  return <div className="provider-settings">
    <div className="provider-settings-intro">
      <h2 className="settings-section-title">{t(mail ? 'Connect your email' : 'Connections')}</h2>
      <p className="model-muted">{t(mail ? 'Choose where your mail is. Kami can then search it, and only reads it unless you allow more.' : 'Connect your mail, calendars, files, tasks and code. Kami keeps a private copy on this Host so it can search them, and uses each account only as you allow here.')}</p>
    </div>
    {failed && <p className="account-error" role="alert">{t('Could not load connections.')}</p>}
    {authorization.error && !authorization.attempt && <p className="account-error" role="alert">{t(authorization.error)}</p>}
    {!data && !failed && <p role="status">{t('Loading connections…')}</p>}
    {data && <>
      {connected.length > 0 && <ul className="provider-list" aria-label={t('Connected accounts')}>
        {connected.map(connection => <Account key={connection.id} user={userId} data={data} connection={connection} expanded={open === connection.id}
          onToggle={() => setOpen(open === connection.id ? undefined : connection.id)} reload={reload} signingIn={authorization.busy}
          onSignIn={() => signIn(connection.id)} />)}
      </ul>}
      {mail ? <>
        {list(Object.keys(mailServices).flatMap(id => data.services.find(service => service.id === id) ?? []))}
        <button type="button" className="text-button" onClick={onAll}>{t('Show all connections')}</button>
      </> : <>
      <h3 className="connection-heading">{t('Add a connection')}</h3>
      {[...new Set(data.services.map(service => service.category))].map(category => <section key={category}>
        <h4 className="connection-category">{t(category)}</h4>
        {list(data.services.filter(service => service.category === category))}
      </section>)}
      <section>
        <h4 className="connection-category">{t('Anything else')}</h4>
        <ul className="provider-list"><li className="provider-row">
          <Row title={t('MCP server')} text={t('Any other service that has an MCP server')} expanded={adding === 'custom'} label={t('Set up {name}', { name: t('MCP server') })} action={t('Set up')} onToggle={() => setAdding(adding === 'custom' ? undefined : 'custom')} />
          {adding === 'custom' && <AddServer user={userId} reload={reload} onAdded={connection => { setAdding(undefined); setOpen(connection.id) }} />}
        </li></ul>
      </section>
      </>}
    </>}
    {authorization.attempt && <AuthorizationDialog state={authorization} connection />}
  </div>
}

export function Row({ title, text, expanded, label, action, onToggle, children }: { title: string; text: ReactNode; expanded: boolean; label: string; action: string; onToggle: () => void; children?: ReactNode }) {
  return <div className="provider-row-main">
    <div className="provider-row-identity"><h3>{title}</h3><p>{text}</p></div>
    <div className="provider-row-actions">{children}
      <button type="button" className="provider-edit" aria-label={label} aria-expanded={expanded} onClick={onToggle}>{action} <ChevronDown size={15} aria-hidden="true" /></button>
    </div>
  </div>
}

function Account({ user, data, connection, expanded, onToggle, onSignIn, signingIn, reload }: { user: string; data: Data; connection: Connection; expanded: boolean; onToggle: () => void; onSignIn: () => void; signingIn: boolean; reload: () => void }) {
  const { t, language } = useLocale()
  const api = connectionsAPI(user), { busy, error, change } = useChange(reload)
  const service = data.services.find(service => service.id === connection.service)
  const [values, setValues] = useState<Record<string, string>>({}), [link, setLink] = useState<string>()
  const name = connection.name === service?.name ? t(connection.name) : connection.name
  const update = (input: ConnectionInput) => change(() => api.update(connection.id, input))
  const items = connection.indexed?.reduce((sum, row) => sum + row.items, 0) ?? 0
  const number = (value: number) => new Intl.NumberFormat(language).format(value)
  const status = connection.status === 'signin' ? t('Sign-in needed') : connection.status === 'failed' ? t('Needs attention') : connection.status === 'connecting' ? t('Connecting…')
    : connection.syncing ? t('Reading your account…') : connection.method === 'signin' ? t('Connected') + ' · ' + t('{count} tools', { count: number(connection.tools ?? 0) })
    : connection.index.length ? t('Connected') + ' · ' + t('{count} items searchable', { count: number(items) }) : t('Connected')
  // The service's own page asks for permission, and the Host notices the result.
  const browse = () => change(async () => { setLink(authorizationURL((await mcpAuthorizationAPI(user).start(connection.id)).url)) })
  useEffect(() => { if (connection.status === 'connected') setLink(undefined) }, [connection.status])
  return <li className="provider-row">
    <Row title={name} text={<>{connection.account && <>{connection.account} · </>}{status}</>} expanded={expanded} label={t('Edit {name}', { name })} action={t('Edit')} onToggle={onToggle}>
      {connection.status === 'connected' && <Check size={15} className="connection-ok" aria-hidden="true" />}
      {connection.status === 'signin' && !link && <button type="button" className="model-secondary" disabled={busy || signingIn} onClick={connection.method === 'app' ? onSignIn : () => { void browse() }}>{t('Sign in')}</button>}
      {link && <a className="model-secondary" href={link} target="_blank" rel="noopener noreferrer">{t('Continue in browser')}<ExternalLink size={14} /></a>}
    </Row>
    {connection.error && <p className="account-error" role="alert">{connection.error === 'Sign in again to allow what you chose.' ? permissionText(language, connection.error) : t(connection.error)}</p>}
    {error && <p className="account-error" role="alert">{error}</p>}
    {expanded && <div className="model-form provider-form"><fieldset disabled={busy}>
      {service?.readOnly ? <ReadOnlyNote /> : <label>{t('What Kami may do')}
        <select value={connection.access} onChange={event => { void update({ access: event.target.value as ConnectionAccess }) }}>
          {(Object.keys(accessLabels) as ConnectionAccess[]).map(access => <option key={access} value={access}>{t(accessLabels[access])}</option>)}
        </select>
      </label>}
      {!!connection.permissions?.length && <div className="connection-checks" role="group" aria-label={permissionText(language, 'What Kami may use')}><strong>{permissionText(language, 'What Kami may use')}</strong>
        {connection.permissions.map(part => {
          const parts = toggled(connection.permissions!, part.id)
          return <div key={part.id} className="connection-permission"><label><input type="checkbox" checked={part.chosen} disabled={!parts} onChange={() => { if (parts) void update({ parts }) }} />
            <span>{t(part.name)}<small>{part.missing && connection.status !== 'signin' ? permissionText(language, part.allowed ? '{service} allows only reading here so far.' : '{service} has not allowed this yet.', { service: accountName(connection.service) ?? connection.name }) : permissionText(language, permissionHints[part.id])}</small></span></label>
            {part.missing && connection.status !== 'signin' && <button type="button" className="model-secondary" disabled={signingIn} aria-label={permissionText(language, 'Allow') + ': ' + t(part.name)} onClick={onSignIn}>{permissionText(language, 'Allow')}</button>}</div>
        })}
      </div>}
      {!!service?.sources?.length && connection.method !== 'signin' && <div className="connection-checks" role="group" aria-label={t('Keep searchable')}><strong>{t('Keep searchable')}</strong>
        {service.sources.filter(source => connection.permissions?.find(part => part.id === source.id)?.chosen ?? true).map(source => {
          const row = connection.indexed?.find(row => row.source === source.id), on = connection.index.includes(source.id)
          return <label key={source.id}><input type="checkbox" checked={on} onChange={() => { void update({ index: on ? connection.index.filter(id => id !== source.id) : [...connection.index, source.id] }) }} />
            <span>{t(source.name)}<small>{!on ? '' : row?.error ? row.error : row?.at ? t('{count} items, updated {time}', { count: number(row.items), time: new Date(row.at).toLocaleString(language, { dateStyle: 'medium', timeStyle: 'short' }) }) : t('Waiting to be read')}</small></span></label>
        })}
      </div>}
      {connection.method === 'token' && !service?.readOnly && <div className="connection-checks"><label><input type="checkbox" checked={connection.shell} onChange={() => { void update({ shell: !connection.shell }) }} />
        <span>{t('Share with command-line tools')}<small>{t('Gives the token to commands Kami runs, so skills made for OpenClaw or Hermes work. Commands can then use it without asking you.')}</small></span></label></div>}
      {service && connection.method !== 'signin' && <details><summary>{t('Replace the credentials')}</summary>
        <form onSubmit={event => { event.preventDefault(); void update({ values }).then(saved => { if (saved) setValues({}) }) }}>
          <Fields fields={(service.fields ?? []).map(field => field.secret ? { ...field, placeholder: t('Leave blank to keep the saved key'), optional: true } : { ...field, default: connection.values?.[field.id] || field.default })} values={values} onChange={setValues} />
          <button type="submit" className="model-secondary" disabled={!Object.values(values).some(value => value.trim())}>{t('Save')}</button>
        </form>
      </details>}
      <div className="model-settings-actions">
        {connection.method !== 'signin' && connection.index.length > 0 && <button type="button" className="model-secondary" disabled={connection.syncing} onClick={() => { void change(() => api.sync(connection.id)) }}><RefreshCw size={14} aria-hidden="true" /> {t('Update now')}</button>}
        {connection.method === 'app' && connection.status !== 'signin' && <button type="button" className="model-secondary" disabled={signingIn} onClick={onSignIn}>{t('Sign in again')}</button>}
        <RemoveButton busy={busy} warning={t('This deletes the sign-in and the searchable copy from Kami. Nothing changes in the account itself.')} onRemove={() => { void change(() => api.remove(connection.id)) }} />
      </div>
    </fieldset></div>}
  </li>
}

function ReadOnlyNote() {
  const { t } = useLocale()
  return <p className="model-muted">{t('Kami can only read this mail. It cannot send, change or delete any.')}</p>
}

function Fields({ fields, values, onChange }: { fields: ConnectionField[]; values: Record<string, string>; onChange: (values: Record<string, string>) => void }) {
  const { t } = useLocale()
  return <>{fields.map(field => <label key={field.id}>{t(field.label)}
    <input type={field.secret ? 'password' : 'text'} autoComplete="off" spellCheck={false} maxLength={8192} required={!field.optional && !field.default} placeholder={field.placeholder}
      value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChange={event => onChange({ ...values, [field.id]: event.target.value })} /></label>)}</>
}

function AddService({ user, service, redirect, reload, onAdded }: { user: string; service: ConnectionService; redirect: string; reload: () => void; onAdded: (connection: Connection) => void }) {
  const { t, language } = useLocale(), { busy, error, change } = useChange(reload)
  const [parts, setParts] = useState((service.permissions ?? []).slice(0, 1).map(part => part.id))
  // A key gives search. The browser sign-in needs no setup but only live tools.
  const [method, setMethod] = useState<ConnectionMethod>(service.methods[service.methods.length - 1])
  const [values, setValues] = useState<Record<string, string>>({}), [access, setAccess] = useState<ConnectionAccess>('read')
  return <form className="model-form provider-form" onSubmit={event => {
    event.preventDefault()
    void change(async () => onAdded(await connectionsAPI(user).add(method === 'signin' ? { service: service.id, method } : { service: service.id, method, values, ...(!service.readOnly && { access }), ...(service.permissions?.length && { parts }) })))
  }}><fieldset disabled={busy}>
    {service.methods.length > 1 && <div className="connection-checks" role="radiogroup" aria-label={t('How to connect')}>
      {[...service.methods].reverse().map(option => <label key={option}><input type="radio" name={'method-' + service.id} checked={method === option} onChange={() => setMethod(option)} />
        <span>{t(methodLabels[option])}<small>{t(option === 'signin' ? 'No setup, but Kami cannot search a copy of your account.' : 'Kami can also search everything in the account.')}</small></span></label>)}
    </div>}
    {method !== 'signin' && <>
      <Steps steps={service.steps ?? []} help={service.help}>{method === 'app' && <p className="model-muted">{t('Redirect address')}: <code>{service.id === 'spotify' ? 'http://127.0.0.1:47215/callback' : redirect}</code></p>}</Steps>
      {service.id === 'spotify' && <p className="model-muted">{t('Spotify uses PKCE; only your client ID is needed.')}</p>}
      <Fields fields={service.fields ?? []} values={values} onChange={setValues} />
      {!!service.permissions?.length && <div className="connection-checks" role="group" aria-label={permissionText(language, 'What Kami may use')}><strong>{permissionText(language, 'What Kami may use')}</strong>
        {service.permissions.map(part => <label key={part.id}><input type="checkbox" checked={parts.includes(part.id)} onChange={event => setParts(event.target.checked ? [...parts, part.id] : parts.filter(id => id !== part.id))} />
          <span>{t(part.name)}<small>{permissionText(language, permissionHints[part.id])}</small></span></label>)}
      </div>}
      {service.readOnly ? <ReadOnlyNote /> : <label>{t('What Kami may do')}<select value={access} onChange={event => setAccess(event.target.value as ConnectionAccess)}>
        {(Object.keys(accessLabels) as ConnectionAccess[]).map(option => <option key={option} value={option}>{t(accessLabels[option])}</option>)}
      </select></label>}
    </>}
    {error && <p className="account-error" role="alert">{error}</p>}
    <button type="submit" className="account-submit" disabled={method !== 'signin' && !!service.permissions?.length && !parts.length}>{t(busy ? 'Connecting…' : 'Connect')}</button>
  </fieldset></form>
}

function AddServer({ user, reload, onAdded }: { user: string; reload: () => void; onAdded: (connection: Connection) => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload)
  const [name, setName] = useState(''), [url, setURL] = useState(''), [token, setToken] = useState('')
  return <form className="model-form provider-form" onSubmit={event => {
    event.preventDefault()
    void change(async () => onAdded(await connectionsAPI(user).add({ service: 'custom', name, url, values: token.trim() ? { token } : {} })))
  }}><fieldset disabled={busy}>
    <label>{t('Name')}<input value={name} required maxLength={60} onChange={event => setName(event.target.value)} /></label>
    <label>{t('Server address')}<input type="url" value={url} required maxLength={2048} placeholder="https://example.com/mcp" onChange={event => setURL(event.target.value)} /></label>
    <label>{t('Access token')}<input type="password" value={token} maxLength={8192} autoComplete="off" onChange={event => setToken(event.target.value)} /><small>{t('Leave empty if the server asks you to sign in or needs no account.')}</small></label>
    {error && <p className="account-error" role="alert">{error}</p>}
    <button type="submit" className="account-submit">{t(busy ? 'Connecting…' : 'Connect')}</button>
  </fieldset></form>
}
