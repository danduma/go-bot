import { useEffect, useState } from 'react'
import { Check, Plug } from 'lucide-react'
import type { ConnectCard as Card } from '../chat/cards/card'
import { CardFrame } from '../chat/cards/CardView'
import { useLocale } from '../locale'
import type { ConnectionField } from '../api/connectionCalls'
import { googleSetup, setupInput, signInAddress } from './connectChat'
import { connectText } from './text'
import { connectSetupError } from './setupErrors'
import { connectSetupText, setupNotes } from './setupText'
import { useConnectFlow } from './useConnectFlow'
import { useConnectAuthorization } from './useConnectAuthorization'
import { AuthorizationDialog, MCPAuthorizationDialog } from '../extensions/Authorizations'

export function ConnectCard({ callId, card }: { callId: string; card: Card }) {
  const { t, language } = useLocale()
  const { flow, busy, failed, load, start, check } = useConnectFlow(callId)
  const auth = useConnectAuthorization(flow, load)
  const [values, setValues] = useState<Record<string, string>>({})
  useEffect(() => setValues({}), [flow?.step, flow?.status])
  const st = (key: string) => connectSetupText(language, key)
  const ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const guide = card.service === 'google' && flow?.status === 'setup' && flow.step ? googleSetup[flow.step] : undefined
  const url = signInAddress(flow?.url)
  const complete = flow?.status === 'completed'
  const status = complete ? ct('Your task has continued.') : flow?.status === 'resuming' ? ct('Continuing your task…')
    : flow?.status === 'signin' ? t('Sign-in needed') : flow?.status === 'connecting' ? t('Connecting…') : undefined
  const input = setupInput(flow, values)
  // Offered before the guided steps, for someone who already has a client.
  const existing = flow?.step === 'project' ? flow.fields?.find(field => field.id === 'desktopJSON') : undefined
  const field = (field: ConnectionField) => <label key={field.id}>{st(t(field.label))}{field.id === 'confirmation'
    ? <input type="checkbox" required disabled={busy} checked={values[field.id] === 'true'} onChange={event => setValues(before => ({ ...before, [field.id]: String(event.target.checked) }))} />
    : field.id === 'desktopJSON' ? <textarea autoComplete="off" spellCheck={false} required={input.required(field)} disabled={busy} maxLength={8192} value={values[field.id] ?? ''} onChange={event => setValues(before => ({ ...before, [field.id]: event.target.value }))} />
    : <input type={field.secret ? 'password' : 'text'} autoComplete="off" spellCheck={false}
      required={input.required(field)} maxLength={8192} placeholder={field.placeholder} disabled={busy}
      value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChange={event => setValues(before => ({ ...before, [field.id]: event.target.value }))} />}</label>
  return <CardFrame icon={complete ? <Check size={17} /> : <Plug size={17} />} title={card.text} note={[status, flow?.account].filter(Boolean).join(' · ')}>
    {card.reason && !complete && <p>{card.reason}</p>}
    <p>{ct('New connections can only read. You can allow changes in Settings.')}</p>
    {!complete && <p>{ct('Your task will continue after sign-in, even if you close Kami.')}</p>}
    {flow?.error && <p role="alert">{connectSetupError(language, flow.error)}</p>}
    {((failed && !flow?.error) || auth.failed) && <p role="alert">{t('Could not load connections.')}</p>}
    {(auth.authorization.error || auth.mcp.error) && <p role="alert">{t(auth.authorization.error || auth.mcp.error)}</p>}
    {flow?.status === 'setup' && flow.step && <form onSubmit={event => {
      event.preventDefault()
      void check(flow.step!, input.values).then(saved => { if (saved) setValues({}) })
    }} className="model-form">
      {existing && <><p>{st(setupNotes.existing)}</p>{field(existing)}</>}
      {guide && <><strong>{ct(guide.title)}</strong><p>{ct(guide.text)}</p><a href={guide.url} target="_blank" rel="noreferrer">{t('Open the setup page')}</a></>}
      {guide && flow.step && <p>{st(setupNotes[flow.step])}</p>}
      {flow.redirect && <p>{t('Redirect address')}: <code>{flow.redirect}</code></p>}
      {flow.fields?.filter(item => item !== existing).map(field)}
      <button type="submit" className="primary-button" disabled={busy || input.missing}>{ct('Check this step')}</button>
    </form>}
    <div className="chat-card-actions">
      {flow?.status === 'signin' && flow.connectionId && <button type="button" className="primary-button" disabled={busy || auth.opening} onClick={() => void auth.signIn()}>{t('Sign in')}</button>}
      {url && flow?.status === 'signin' && !flow.connectionId && <a className="primary-button" href={url} target="_blank" rel="noreferrer">{t('Continue in browser')}</a>}
      {(!flow || flow.status === 'failed' || flow.status === 'setup' && !flow.step || flow.status === 'signin' && !flow.connectionId && !url) && <button type="button" className="primary-button" disabled={busy} onClick={() => void start()}>{t(flow?.status === 'signin' ? 'Sign in' : 'Connect')}</button>}
      {!complete && <button type="button" className="model-secondary" disabled={busy} onClick={() => void load()}>{t('Refresh')}</button>}
    </div>
    {auth.authorization.attempt && <AuthorizationDialog state={auth.authorization} connection />}
    {auth.mcp.attempt && auth.mcp.selected && <MCPAuthorizationDialog state={auth.mcp} />}
  </CardFrame>
}
