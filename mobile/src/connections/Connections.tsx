import { useCallback, useEffect, useMemo, useState } from 'react'
import { Text, View } from 'react-native'
import { accessLabels, connectionCalls, methodLabels, type Connection, type ConnectionAccess, type ConnectionField, type ConnectionInput, type ConnectionMethod, type ConnectionService, type Connections as Data } from '../../../frontend/src/api/connectionCalls'
import type { TranscriptCache } from '../../../frontend/src/chat/transcriptCache'
import { permissionHints, accountName, toggled } from '../../../frontend/src/connections/permissions'
import { permissionText } from '../../../frontend/src/connections/permissionText'
import { authorizationURL, useAuthorization } from '../../../frontend/src/extensions/useAuthorization'
import type { Controller } from '../api'
import { authorizationAPI, mcpAuthorizationAPI } from '../extensions/api'
import { AuthorizationProgress } from '../extensions/Authorizations'
import { Choice } from '../extensions/Choice'
import { Fold, TextAction, Toggle, Toolbar } from '../extensions/shared'
import { useLocale } from '../locale'
import { Button, Field, Hint, s, SheetScroll } from '../ui'
import { Card, Link, Remove, sender, Steps, useChange, usePolled } from './shared'

type Calls = ReturnType<typeof connectionCalls>
const accessOptions = (Object.keys(accessLabels) as ConnectionAccess[]).map(value => ({ value, label: accessLabels[value] }))

export function Connections({ api, cache }: { api: Controller; cache: TranscriptCache }) {
  const { t } = useLocale(), calls = useMemo(() => connectionCalls(sender(api)), [api])
  const { data, failed, reload } = usePolled(useCallback((signal: AbortSignal) => calls.list(signal), [calls]))
  const authorization = useAuthorization(useMemo(() => authorizationAPI(api), [api]), cache)
  const [open, setOpen] = useState<string>(), signedIn = authorization.attempt?.status === 'authorized'
  useEffect(() => { if (signedIn) reload() }, [signedIn, reload])
  const toggle = (id: string) => setOpen(open === id ? undefined : id)
  // An unfinished sign-in is continued, because only one can run for each account.
  const signIn = (connection: Connection) => {
    const entry = authorization.entries.find(entry => entry.key === 'connector/' + connection.id)
    void (entry?.inFlight && entry.attemptId ? authorization.open(entry.attemptId) : authorization.start('connector/' + connection.id, 'browser'))
  }
  if (authorization.attempt) return <SheetScroll><Toolbar title={authorization.attempt.label} onBack={authorization.close} /><AuthorizationProgress state={authorization} connection /><Hint error>{authorization.error ? t(authorization.error) : undefined}</Hint></SheetScroll>
  return <SheetScroll>
    <Hint>{t('Connect your mail, calendars, files, tasks and code. Kami keeps a private copy on this Host so it can search them, and uses each account only as you allow here.')}</Hint>
    <Hint error>{failed ? t('Could not load connections.') : authorization.error ? t(authorization.error) : undefined}</Hint>
    {!data && !failed && <Hint>{t('Loading connections…')}</Hint>}
    {data && <>
      {data.connections.map(connection => <Account key={connection.id} api={api} calls={calls} data={data} connection={connection} open={open === connection.id} onToggle={() => toggle(connection.id)} reload={reload} signingIn={authorization.busy} onSignIn={() => signIn(connection)} />)}
      <Text accessibilityRole="header" style={[s.body, { fontWeight: '600', marginTop: 10 }]}>{t('Add a connection')}</Text>
      {[...new Set(data.services.map(service => service.category))].map(category => <View key={category} style={{ gap: 10 }}><Text style={s.caption}>{t(category)}</Text>
        {data.services.filter(service => service.category === category).map(service => <Card key={service.id} title={service.name} text={t(service.about)} open={open === 'add/' + service.id} onToggle={() => toggle('add/' + service.id)}>
          <AddService calls={calls} service={service} redirect={data.redirect} reload={reload} onAdded={connection => { setOpen(connection.method === 'signin' ? connection.id : undefined); if (connection.method === 'app') signIn(connection) }} />
        </Card>)}
      </View>)}
      <Text style={s.caption}>{t('Anything else')}</Text>
      <Card title={t('MCP server')} text={t('Any other service that has an MCP server')} open={open === 'add/custom'} onToggle={() => toggle('add/custom')}><AddServer calls={calls} reload={reload} onAdded={connection => setOpen(connection.id)} /></Card>
    </>}
  </SheetScroll>
}

function Account({ api, calls, data, connection, open, onToggle, reload, signingIn, onSignIn }: { api: Controller; calls: Calls; data: Data; connection: Connection; open: boolean; onToggle: () => void; reload: () => void; signingIn: boolean; onSignIn: () => void }) {
  const { t, language } = useLocale(), { busy, error, change } = useChange(reload)
  const service = data.services.find(service => service.id === connection.service)
  const [values, setValues] = useState<Record<string, string>>({}), [link, setLink] = useState<string>()
  const update = (input: ConnectionInput) => change(() => calls.update(connection.id, input))
  const number = (value: number) => new Intl.NumberFormat(language).format(value), items = connection.indexed?.reduce((sum, row) => sum + row.items, 0) ?? 0
  const status = connection.status === 'signin' ? t('Sign-in needed') : connection.status === 'failed' ? t('Needs attention') : connection.status === 'connecting' ? t('Connecting…')
    : connection.syncing ? t('Reading your account…') : connection.method === 'signin' ? t('Connected') + ' · ' + t('{count} tools', { count: number(connection.tools ?? 0) })
    : connection.index.length ? t('Connected') + ' · ' + t('{count} items searchable', { count: number(items) }) : t('Connected')
  useEffect(() => { if (connection.status === 'connected') setLink(undefined) }, [connection.status])
  const browse = () => change(async () => { setLink(authorizationURL((await mcpAuthorizationAPI(api).start(connection.id)).url)) })
  return <Card title={connection.name} text={[connection.account, status].filter(Boolean).join(' · ')} open={open} onToggle={onToggle} below={<>
    <Hint error>{error || (connection.error ? connection.error === 'Sign in again to allow what you chose.' ? permissionText(language, connection.error) : t(connection.error) : undefined)}</Hint>
    {connection.status === 'signin' && !link && <Button label={t('Sign in')} busy={busy || signingIn} onPress={connection.method === 'app' ? onSignIn : () => { void browse() }} />}
    {link && <Link label="Continue in browser" url={link} />}
  </>}>
    {service?.readOnly ? <ReadOnlyNote /> : <Choice label="What Kami may do" value={connection.access} options={accessOptions} disabled={busy} onChange={access => { void update({ access }) }} />}
    {!!connection.permissions?.length && <View><Text style={s.caption}>{permissionText(language, 'What Kami may use')}</Text>{connection.permissions.map(part => {
      const parts = toggled(connection.permissions!, part.id)
      return <View key={part.id}><Toggle label={part.name} checked={part.chosen} disabled={busy || !parts} onChange={() => { if (parts) void update({ parts }) }} />
        {part.missing && connection.status !== 'signin' && <View style={[s.row, { flexWrap: 'wrap' }]}><Text style={[s.meta, { flex: 1 }]}>{permissionText(language, part.allowed ? '{service} allows only reading here so far.' : '{service} has not allowed this yet.', { service: accountName(connection.service) ?? connection.name })}</Text>
          <TextAction label={permissionText(language, 'Allow')} disabled={busy || signingIn} onPress={onSignIn} /></View>}</View>
    })}</View>}
    {connection.method !== 'signin' && !!service?.sources?.length && <View><Text style={s.caption}>{t('Keep searchable')}</Text>{service.sources.filter(source => connection.permissions?.find(part => part.id === source.id)?.chosen ?? true).map(source => {
      const row = connection.indexed?.find(row => row.source === source.id), on = connection.index.includes(source.id)
      return <View key={source.id}><Toggle label={source.name} checked={on} disabled={busy} onChange={() => { void update({ index: on ? connection.index.filter(id => id !== source.id) : [...connection.index, source.id] }) }} />
        {on && <Text style={s.meta}>{row?.error ? row.error : row?.at ? t('{count} items, updated {time}', { count: number(row.items), time: new Date(row.at).toLocaleString(language, { dateStyle: 'medium', timeStyle: 'short' }) }) : t('Waiting to be read')}</Text>}</View>
    })}</View>}
    {connection.method === 'token' && !service?.readOnly && <View><Toggle label="Share with command-line tools" checked={connection.shell} disabled={busy} onChange={shell => { void update({ shell }) }} /><Text style={s.meta}>{t('Gives the token to commands Kami runs, so skills made for OpenClaw or Hermes work. Commands can then use it without asking you.')}</Text></View>}
    {service && connection.method !== 'signin' && <Fold label="Replace the credentials">
      <Fields fields={(service.fields ?? []).map(field => field.secret ? { ...field, placeholder: t('Leave blank to keep the saved key') } : { ...field, default: connection.values?.[field.id] || field.default })} values={values} onChange={setValues} />
      <Button label={t('Save')} busy={busy} disabled={!Object.values(values).some(value => value.trim())} onPress={() => { void update({ values }).then(saved => { if (saved) setValues({}) }) }} />
    </Fold>}
    {connection.method !== 'signin' && connection.index.length > 0 && <TextAction label="Update now" disabled={busy || connection.syncing} onPress={() => { void change(() => calls.sync(connection.id)) }} />}
    {connection.method === 'app' && connection.status !== 'signin' && <TextAction label="Sign in again" disabled={signingIn} onPress={onSignIn} />}
    <Remove busy={busy} warning="This deletes the sign-in and the searchable copy from Kami. Nothing changes in the account itself." onRemove={() => { void change(() => calls.remove(connection.id)) }} />
  </Card>
}

function ReadOnlyNote() {
  const { t } = useLocale()
  return <Hint>{t('Kami can only read this mail. It cannot send, change or delete any.')}</Hint>
}

function Fields({ fields, values, onChange }: { fields: ConnectionField[]; values: Record<string, string>; onChange: (values: Record<string, string>) => void }) {
  const { t } = useLocale()
  return <>{fields.map(field => <Field key={field.id} label={t(field.label)} placeholder={field.placeholder} secureTextEntry={field.secret} autoCorrect={false} maxLength={8192} value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChangeText={value => onChange({ ...values, [field.id]: value })} />)}</>
}

function AddService({ calls, service, redirect, reload, onAdded }: { calls: Calls; service: ConnectionService; redirect: string; reload: () => void; onAdded: (connection: Connection) => void }) {
  const { t, language } = useLocale(), { busy, error, change } = useChange(reload)
  // A key gives search. The browser sign-in needs no setup but only live tools.
  const [method, setMethod] = useState<ConnectionMethod>(service.methods[service.methods.length - 1])
  const [values, setValues] = useState<Record<string, string>>({}), [access, setAccess] = useState<ConnectionAccess>('read')
  const [parts, setParts] = useState((service.permissions ?? []).slice(0, 1).map(part => part.id))
  const missing = method !== 'signin' && (service.fields ?? []).some(field => !field.optional && !field.default && !values[field.id]?.trim())
  return <>
    {service.methods.length > 1 && <><Choice label="How to connect" value={method} options={[...service.methods].reverse().map(value => ({ value, label: methodLabels[value] }))} disabled={busy} onChange={setMethod} />
      <Hint>{t(method === 'signin' ? 'No setup, but Kami cannot search a copy of your account.' : 'Kami can also search everything in the account.')}</Hint></>}
    {method !== 'signin' && <>
      <Steps steps={service.steps ?? []} help={service.help} />
      {method === 'app' && <Text selectable style={s.meta}>{t('Redirect address')}: {service.id === 'spotify' ? 'http://127.0.0.1:47215/callback' : redirect}</Text>}
      {service.id === 'spotify' && <Hint>{t('Spotify uses PKCE; only your client ID is needed.')}</Hint>}
      <Fields fields={service.fields ?? []} values={values} onChange={setValues} />
      {!!service.permissions?.length && <View><Text style={s.caption}>{permissionText(language, 'What Kami may use')}</Text>{service.permissions.map(part => <View key={part.id}>
        <Toggle label={part.name} checked={parts.includes(part.id)} disabled={busy} onChange={on => setParts(on ? [...parts, part.id] : parts.filter(id => id !== part.id))} /><Text style={s.meta}>{permissionText(language, permissionHints[part.id])}</Text></View>)}</View>}
      {service.readOnly ? <ReadOnlyNote /> : <Choice label="What Kami may do" value={access} options={accessOptions} disabled={busy} onChange={setAccess} />}
    </>}
    <Hint error>{error}</Hint>
    <Button primary label={t(busy ? 'Connecting…' : 'Connect')} busy={busy} disabled={missing || !!service.permissions?.length && !parts.length} onPress={() => { void change(async () => onAdded(await calls.add(method === 'signin' ? { service: service.id, method } : { service: service.id, method, values, ...(!service.readOnly && { access }), ...(service.permissions?.length && { parts }) }))) }} />
  </>
}

function AddServer({ calls, reload, onAdded }: { calls: Calls; reload: () => void; onAdded: (connection: Connection) => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload)
  const [name, setName] = useState(''), [url, setURL] = useState(''), [token, setToken] = useState('')
  return <>
    <Field label={t('Name')} value={name} maxLength={60} onChangeText={setName} />
    <Field label={t('Server address')} value={url} maxLength={2048} keyboardType="url" autoCorrect={false} placeholder="https://example.com/mcp" onChangeText={setURL} />
    <Field label={t('Access token')} value={token} maxLength={8192} secureTextEntry onChangeText={setToken} />
    <Hint>{t('Leave empty if the server asks you to sign in or needs no account.')}</Hint><Hint error>{error}</Hint>
    <Button primary label={t(busy ? 'Connecting…' : 'Connect')} busy={busy} disabled={!name.trim() || !url.trim()} onPress={() => { void change(async () => onAdded(await calls.add({ service: 'custom', name, url, values: token.trim() ? { token } : {} }))) }} />
  </>
}
