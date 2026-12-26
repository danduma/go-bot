import { memo, useEffect, useRef, useState } from 'react'
import { Check, Copy, ExternalLink, LoaderCircle, UserRoundKey } from 'lucide-react'
import { CardFrame } from '../chat/cards/CardView'
import { copyMarkdown } from '../chat/MarkdownText'
import { authorizationURL } from '../extensions/useAuthorization'
import { useLocale } from '../locale'
import { reason } from '../settings/reason'
import type { AgentSignIn } from '../api/agentCalls'
import { cliNames } from './text'
import { useAccount, useAgents, useSignIn } from './useAgents'
import './agents.css'

/** What is left to do for one sign-in. The Host carries it on while nothing shows it. */
export function SignInSteps({ attempt, onAgain }: { attempt: AgentSignIn; onAgain?: () => Promise<unknown> }) {
  const { t } = useLocale(), manager = useAgents()!, name = cliNames[attempt.cli] ?? attempt.cli
  const other = useAccount(attempt.sameAs ?? '')
  const [code, setCode] = useState(''), [copied, setCopied] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const alive = useRef(true)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  useEffect(() => { setError(''); setCopied(false) }, [attempt.id, attempt.state])
  async function run(work: () => Promise<unknown>) {
    setBusy(true); setError('')
    try { await work() }
    catch (failure) { if (alive.current) setError(reason(failure, t('Could not continue the sign-in. Try again.'))) }
    finally { if (alive.current) setBusy(false) }
  }
  const url = authorizationURL(attempt.url)
  const waits = attempt.state === 'installing' ? t('Installing {name}…', { name }) : attempt.state === 'checking' ? t('Checking the sign-in…')
    : attempt.state !== 'waiting' ? '' : !url ? t('Preparing the sign-in page…') : attempt.needsCode ? '' : t('Waiting for you to finish on that page…')
  const failed = attempt.reason === 'already_signed_in' ? other ? t('This account is already here as {name}.', { name: other.account.name }) : t('This account is already here.')
    : attempt.reason === 'cancelled' ? t('The sign-in was cancelled.') : attempt.error || t('The sign-in did not work.')
  return <div className="agent-sign-in">
    {attempt.state === 'waiting' && url && <>
      {attempt.userCode && <div className="agent-code"><p>{t('Copy this code. The page asks for it.')}</p>
        <code>{attempt.userCode}</code>
        <button type="button" className="model-secondary" onClick={() => { void copyMarkdown(attempt.userCode!).then(() => { if (alive.current) setCopied(true) }, () => { if (alive.current) setError(t('Copy failed. Try again.')) }) }}>{copied ? <Check size={14} /> : <Copy size={14} />}{t(copied ? 'Copied' : 'Copy code')}</button>
      </div>}
      <a className="primary-button" href={url} target="_blank" rel="noopener noreferrer">{t('Open sign-in page')}<ExternalLink size={14} /></a>
      {attempt.needsCode && <form className="agent-code-form" onSubmit={event => { event.preventDefault(); void run(async () => { await manager.giveCode(attempt.id, code.trim()); if (alive.current) setCode('') }) }}>
        <label>{t('Code or address from that page')}<input value={code} autoComplete="one-time-code" spellCheck={false} maxLength={16384} disabled={busy} onChange={event => setCode(event.target.value)} /></label>
        <button type="submit" className="account-submit" disabled={busy || !code.trim()}>{t('Continue')}</button>
      </form>}
    </>}
    {waits && <p className="extension-auth-wait" role="status"><LoaderCircle size={17} className="extension-auth-spinner" />{waits}</p>}
    {attempt.state === 'done' && <p className="extension-auth-complete" role="status"><Check size={19} />{t('Signed in.')}</p>}
    {(attempt.state === 'failed' || attempt.state === 'expired') && <>
      <p role="alert">{attempt.state === 'expired' ? t('This sign-in took too long and has ended.') : failed}</p>
      {onAgain ? <button type="button" className="account-submit" disabled={busy} onClick={() => { void run(onAgain) }}>{t('Start a new sign-in')}</button> : <p>{t('Start it again in Settings, under Agents.')}</p>}
    </>}
    {error && <p role="alert" className="feedback">{error}</p>}
  </div>
}

/** A sign-in that Kami began in the chat. */
export const SignInCard = memo(function SignInCard({ account: id }: { account: string }) {
  const { t } = useLocale(), manager = useAgents(), account = useAccount(id), attempt = useSignIn(account?.signIn?.id ?? '')
  if (!account || !attempt) return null
  return <div className="message"><CardFrame icon={<UserRoundKey size={17} />} title={t('Sign in to {name}', { name: cliNames[account.account.cli] ?? account.account.cli })} note={account.account.name}>
    {/* The Host does not say which provider OpenCode was signing in to, and Settings asks. */}
    <SignInSteps attempt={attempt} onAgain={account.account.cli === 'opencode' ? undefined : () => manager!.signInAgain(id)} />
  </CardFrame></div>
})
