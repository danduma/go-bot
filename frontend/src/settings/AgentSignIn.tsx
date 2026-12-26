import { useEffect, useRef, useState } from 'react'
import { ChevronRight, UserRoundKey, X } from 'lucide-react'
import type { AgentAccount, AgentCLIId, AgentLogin } from '../api/agentCalls'
import { signInEnded } from '../agents/AgentsManager'
import { SignInSteps } from '../agents/SignInSteps'
import { cliMakers, cliNames } from '../agents/text'
import { useAccount, useAgents, useSignIn } from '../agents/useAgents'
import { useReturnFocus } from '../extensions/shared'
import { useLocale } from '../locale'
import { reason } from './reason'

/** `choose` picks a CLI for a new account; `service` asks OpenCode's question, for a new account or one to sign in again. */
export type SignInStep = { step: 'choose' } | { step: 'service'; account?: string } | { step: 'attempt'; id: string }

// OpenCode knows many more, which can be typed. These are its names for them.
const services = [['opencode', 'OpenCode'], ['openai', 'OpenAI'], ['anthropic', 'Anthropic'], ['openrouter', 'OpenRouter'], ['google', 'Google']] as const

export function CLIChoices({ busy, onChoose }: { busy: boolean; onChoose: (cli: AgentCLIId) => void }) {
  const { t } = useLocale()
  return <div className="agent-choices">{(Object.keys(cliNames) as AgentCLIId[]).map(cli => <button key={cli} type="button" disabled={busy} onClick={() => onChoose(cli)}>
    <span><strong>{cliNames[cli]}</strong><small>{t(cliMakers[cli])}</small></span><ChevronRight size={16} aria-hidden="true" />
  </button>)}</div>
}

/** Begins a sign-in, with the question that OpenCode needs first. */
export function useBeginSignIn(onStep: (step: SignInStep) => void) {
  const { t } = useLocale(), manager = useAgents()!
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  async function begin(work: () => Promise<string>) {
    setBusy(true); setError('')
    try { onStep({ step: 'attempt', id: await work() }) }
    catch (failure) { setError(reason(failure, t('Could not start the sign-in. Try again.'))) }
    finally { setBusy(false) }
  }
  return {
    busy, error, clear: () => setError(''),
    add(cli: AgentCLIId, login: AgentLogin = {}) { void begin(() => manager.addAccount({ cli, ...login })) },
    choose(cli: AgentCLIId) { if (cli === 'opencode') onStep({ step: 'service' }); else this.add(cli) },
    again({ account }: AgentAccount, login?: AgentLogin) {
      if (account.cli === 'opencode' && !login) onStep({ step: 'service', account: account.id })
      else void begin(() => manager.signInAgain(account.id, login))
    },
  }
}

export function AgentSignInDialog({ step, onStep, onClose }: { step: SignInStep; onStep: (step: SignInStep) => void; onClose: () => void }) {
  const { t } = useLocale(), manager = useAgents()!, dialog = useRef<HTMLDialogElement>(null)
  const attempt = useSignIn(step.step === 'attempt' ? step.id : ''), account = useAccount(attempt?.accountId ?? (step.step === 'service' ? step.account ?? '' : ''))
  const begin = useBeginSignIn(onStep), [cancelling, setCancelling] = useState(false), [cancelError, setCancelError] = useState('')
  useReturnFocus()
  useEffect(() => { dialog.current?.showModal() }, [])
  const open = attempt && !signInEnded(attempt)
  // Another device cancelled it, or its account was removed.
  const gone = step.step === 'attempt' && !attempt
  const again = async () => {
    if (account) begin.again(account)
    else if (attempt) begin.choose(attempt.cli)
  }
  async function cancel() {
    setCancelling(true); setCancelError('')
    try { await manager.cancelSignIn(attempt!.id); onClose() }
    catch { setCancelError(t('The sign-in could not be cancelled. Try again.')); setCancelling(false) }
  }
  const title = attempt ? t('Sign in to {name}', { name: cliNames[attempt.cli] ?? attempt.cli }) : step.step === 'service' ? t('Sign in to {name}', { name: cliNames.opencode }) : t('Add account')
  return <dialog ref={dialog} className="extension-auth-dialog" aria-labelledby="agent-sign-in-title" onCancel={event => { event.preventDefault(); onClose() }} onClick={event => {
    if (event.target !== event.currentTarget) return
    const { left, right, top, bottom } = event.currentTarget.getBoundingClientRect()
    if (event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom) onClose()
  }}>
    <header className="extension-auth-heading"><UserRoundKey size={21} strokeWidth={1.6} /><div><h2 id="agent-sign-in-title">{title}</h2>{account && <p>{account.account.name}</p>}</div><button type="button" className="extension-icon" aria-label={t('Close')} onClick={onClose}><X size={19} /></button></header>
    <div className="extension-auth-content">
      {step.step === 'choose' && <><p>{t('Which agent do you want to add?')}</p><CLIChoices busy={begin.busy} onChoose={cli => begin.choose(cli)} /></>}
      {step.step === 'service' && <ServiceForm busy={begin.busy} onSubmit={login => { if (account) begin.again(account, login); else begin.add('opencode', login) }} />}
      {attempt && <SignInSteps attempt={attempt} onAgain={again} />}
      {gone && <><p role="status">{t('This sign-in has ended.')}</p><button type="button" className="account-submit" onClick={() => onStep({ step: 'choose' })}>{t('Start a new sign-in')}</button></>}
      {(begin.error || cancelError) && <p role="alert" className="feedback">{begin.error || cancelError}</p>}
      {open && <p className="model-muted">{t('You can close this. The sign-in goes on, and Add account returns to it.')}</p>}
      {attempt && <div className="extension-actions">
        {open ? <button type="button" className="model-secondary" disabled={cancelling} onClick={() => { void cancel() }}>{t('Cancel sign-in')}</button>
          : <button type="button" className="model-secondary" onClick={onClose}>{t('Done')}</button>}
        {open && <button type="button" className="extension-text" onClick={() => onStep({ step: 'choose' })}>{t('Add another account')}</button>}
      </div>}
    </div>
  </dialog>
}

function ServiceForm({ busy, onSubmit }: { busy: boolean; onSubmit: (login: AgentLogin) => void }) {
  const { t } = useLocale(), [service, setService] = useState('opencode'), [other, setOther] = useState(''), [apiKey, setKey] = useState('')
  const id = service || other.trim()
  return <form className="extension-auth-question model-form" onSubmit={event => { event.preventDefault(); onSubmit({ service: id, ...(apiKey.trim() && { apiKey: apiKey.trim() }) }) }}><fieldset disabled={busy}>
    <label>{t('Provider')}<select value={service} onChange={event => setService(event.target.value)}>
      {services.map(([id, name]) => <option key={id} value={id}>{name}</option>)}<option value="">{t('Another provider')}</option>
    </select></label>
    {!service && <label>{t('OpenCode’s name for it')}<input value={other} required spellCheck={false} autoCapitalize="none" maxLength={100} placeholder="mistral" onChange={event => setOther(event.target.value)} /></label>}
    <label>{t('API key')}<input type="password" value={apiKey} autoComplete="off" maxLength={8192} onChange={event => setKey(event.target.value)} /><small>{t('Leave it empty to sign in on the provider’s page.')}</small></label>
    <div className="extension-actions"><button type="submit" className="account-submit" disabled={!id}>{t('Continue')}</button></div>
  </fieldset></form>
}
