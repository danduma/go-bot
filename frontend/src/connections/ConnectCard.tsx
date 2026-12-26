import { useEffect, useRef, useState, type FormEvent } from 'react'
import { CalendarDays, Check, Folder, Mail, Plug, X } from 'lucide-react'
import type { ConnectCard as Card } from '../chat/cards/card'
import { CardFrame } from '../chat/cards/CardView'
import { useLocale } from '../locale'
import type { ConnectionField } from '../api/connectionCalls'
import { clientFile, googleSetup, setupInput, setupPath, signInAddress, type ConnectFlow } from './connectChat'
import { connectText } from './text'
import { permissionText, type PermissionText } from './permissionText'
import { connectView, explanation, permissionHints } from './permissions'
import { connectSetupError } from './setupErrors'
import { connectSetupText, setupNotes } from './setupText'
import { useConnectFlow } from './useConnectFlow'
import { useConnectAuthorization } from './useConnectAuthorization'
import { AuthorizationDialog, MCPAuthorizationDialog } from '../extensions/Authorizations'
import { JSONFile } from '../extensions/JSONFile'
import './connect.css'

const icons = { mail: Mail, calendar: CalendarDays, files: Folder } as const

export function ConnectCard({ callId, card }: { callId: string; card: Card }) {
  const { t, language } = useLocale()
  const { flow, busy, failed, unread, load, start, check } = useConnectFlow(callId)
  const auth = useConnectAuthorization(flow, load)
  const [touched, setTouched] = useState<Record<string, boolean>>({}), [explaining, setExplaining] = useState(false)
  const pt = (key: PermissionText, values?: Record<string, string>) => permissionText(language, key, values)
  const ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const view = connectView(card, flow, touched)
  const url = signInAddress(flow?.url), done = flow?.status === 'completed' || flow?.status === 'resuming'
  const signing = flow?.status === 'signin' || flow?.status === 'connecting'
  const problem = flow?.error ? connectSetupError(language, flow.error) : undefined
  // Nothing on the card is certain while the Host does not answer.
  const unreachable = unread || (failed || auth.failed) && !problem

  // One tap goes on to the sign-in, when the account needs no setup first.
  async function go() {
    const next = await start(view?.send)
    if (next?.status === 'signin' && next.connectionId) await auth.signIn(next)
  }
  const Icon = view?.rows.length === 1 || card.permissions?.length === 1 ? icons[(card.permissions?.[0] ?? 'mail') as keyof typeof icons] ?? Plug : view ? Mail : Plug
  if (done) return <CardFrame icon={<Check size={17} />} title={view ? view.connected.map(name => t(name)).join(', ') || view.account : card.text} note={[flow.account, pt('Connected')].filter(Boolean).join(' · ')}>
    {!!view?.refused.length && <p className="connect-refused">{pt('{name} was not allowed.', { name: view.refused.map(name => t(name)).join(', ') })}</p>}
  </CardFrame>

  const title = view ? pt(view.changes ? 'Allow changes in {name}' : 'Connect {name}', { name: t(view.title) }) : card.text
  const promise = !view ? ct('New connections can only read. You can allow changes in Settings.') : flow?.access === 'write' ? pt('Kami may make changes here without asking, as you chose in Settings.')
    : pt(view.changes ? 'Kami can then organize things here, such as archive or label. It never sends or permanently deletes anything without your approval.' : 'Kami can read what you tick. It never sends or permanently deletes anything without your approval.')
  const setup = flow?.status === 'setup' && flow.step
  const label = view ? pt('Continue with {service}', { service: view.account }) : t(signing ? 'Sign in' : 'Connect')
  return <CardFrame icon={<Icon size={17} />} title={title} note={<>{promise}{view && <> <button type="button" className="text-button connect-more" onClick={() => setExplaining(true)}>{pt('Find out more')}</button></>}</>}>
    {!setup && view && !view.changes && <div className="connect-permissions" role="group" aria-label={pt('What Kami may use')}>
      {view.rows.map(row => <label key={row.id}><input type="checkbox" checked={row.ticked} disabled={row.fixed || busy} onChange={event => setTouched(before => ({ ...before, [row.id]: event.target.checked }))} />
        <span>{t(row.name)}<small>{pt(row.allowed ? 'Connected' : permissionHints[row.id])}</small></span></label>)}
    </div>}
    {signing && !problem && !unreachable && <p className="connect-waiting"><strong>{view ? pt('Finish signing in with {service} to go on.', { service: view.account }) : t(flow?.status === 'connecting' ? 'Connecting…' : 'Sign-in needed')}</strong> {ct('Your task will continue after sign-in, even if you close Kami.')}</p>}
    {problem && !unread && <p role="alert">{problem}</p>}
    {unreachable && <p role="alert">{unread ? pt('Could not reach Kami.') : t('Could not continue the sign-in. Try again.')}</p>}
    {/* A failed check keeps the form, with everything typed into it. */}
    {setup ? <Setup key={setup} card={card} flow={flow} busy={busy} check={async values => {
        const next = await check(setup, values)
        if (next?.status === 'signin' && next.connectionId) await auth.signIn(next)
        return !!next
      }} />
      : unreachable ? <div className="connect-actions"><button type="button" className="primary-button" disabled={busy || auth.opening} onClick={() => void (unread || !flow ? load() : go())}>{pt('Try again')}</button></div>
      : <div className="connect-actions">
        {signing && url && !flow?.connectionId ? <a className="primary-button" href={url} target="_blank" rel="noreferrer">{t('Continue in browser')}</a>
          : <button type="button" className="primary-button" disabled={busy || auth.opening || !flow || view && !view.ready} onClick={() => void go()}>{label}</button>}
      </div>}
    {explaining && view && <Explanation service={view.account} onClose={() => setExplaining(false)} />}
    {auth.authorization.attempt && <AuthorizationDialog state={auth.authorization} connection />}
    {auth.mcp.attempt && auth.mcp.selected && <MCPAuthorizationDialog state={auth.mcp} />}
  </CardFrame>
}

function Explanation({ service, onClose }: { service: string; onClose: () => void }) {
  const { t, language } = useLocale(), dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal() }, [])
  return <dialog className="model-required-dialog connect-explanation" ref={dialog} onCancel={onClose} onClick={event => { if (event.target === event.currentTarget) onClose() }} aria-labelledby="connect-explanation-title">
    <button type="button" className="icon-button model-required-close" aria-label={t('Close')} onClick={onClose}><X size={19} /></button>
    <h2 id="connect-explanation-title">{permissionText(language, 'What Kami can do with your {service} account', { service })}</h2>
    <dl>{explanation.map(([title, text]) => <div key={title}><dt>{permissionText(language, title)}</dt><dd>{permissionText(language, text, { service })}</dd></div>)}</dl>
  </dialog>
}

/** The steps for an account that needs the owner's own application. */
function Setup({ card, flow, busy, check }: { card: Card; flow: ConnectFlow; busy: boolean; check: (values: Record<string, string>) => Promise<boolean> }) {
  const { t, language } = useLocale(), [values, setValues] = useState<Record<string, string>>({})
  const st = (key: string) => connectSetupText(language, key), ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const step = flow.step!, guide = card.service === 'google' ? googleSetup[step] : undefined, input = setupInput(flow, values)
  const [path, setPath] = useState(() => setupPath(flow))
  const file = path === 'have' || !path && flow.fields?.some(field => field.id === clientFile)
  const change = (id: string, value: string) => setValues(before => ({ ...before, [id]: value }))
  const field = (field: ConnectionField) => <label key={field.id}>{st(t(field.label))}{field.id === 'confirmation'
    ? <input type="checkbox" required disabled={busy} checked={values[field.id] === 'true'} onChange={event => change(field.id, String(event.target.checked))} />
    : <input type={field.secret ? 'password' : 'text'} autoComplete="off" spellCheck={false}
      required={input.required(field)} maxLength={8192} placeholder={field.placeholder} disabled={busy}
      value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChange={event => change(field.id, event.target.value)} />}</label>
  const submit = (event: FormEvent) => { event.preventDefault(); if (!file) void check(values).then(saved => { if (saved) setValues({}) }) }
  return <form onSubmit={submit} className="model-form connect-setup">
    {path && <div className="connect-paths" role="tablist">{([['have', 'Have credentials'], ['create', 'Create new']] as const).map(([id, label]) => <button key={id} type="button" role="tab" aria-selected={path === id} disabled={busy} onClick={() => setPath(id)}>{st(label)}</button>)}</div>}
    {path === 'have' ? <p>{st(setupNotes.existing)}</p>
      : guide && <><strong>{ct(guide.title)}</strong><p>{ct(guide.text)}</p><a href={guide.url} target="_blank" rel="noreferrer">{t('Open the setup page')}</a><p>{st(setupNotes[step])}</p></>}
    {flow.redirect && path !== 'have' && <p>{t('Redirect address')}: <code>{flow.redirect}</code></p>}
    {file ? <JSONFile primary busy={busy} onChoose={json => void check({ [clientFile]: json })} />
      : <>{input.fields.map(field)}<button type="submit" className="primary-button" disabled={busy || input.missing}>{ct('Check this step')}</button></>}
  </form>
}
