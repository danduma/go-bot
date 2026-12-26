import { useState } from 'react'
import type { AgentAccount, AgentCLIId, AgentLogin, AgentSignIn } from '../api/agentCalls'
import { signInEnded, type AgentsManager } from './AgentsManager'
import { cliNames } from './text'
import { useAgents } from './useAgents'

/** `choose` picks a CLI for a new account; `service` asks OpenCode's question, for a new account or one to sign in again. */
export type SignInStep = { step: 'choose' } | { step: 'service'; account?: string } | { step: 'attempt'; id: string }

// OpenCode knows many more, which can be typed. These are its names for them.
export const services = [['opencode', 'OpenCode'], ['openai', 'OpenAI'], ['anthropic', 'Anthropic'], ['openrouter', 'OpenRouter'], ['google', 'Google']] as const

/** Where Add account begins. Leaving an earlier sign-in of a new account did not end it, so this returns to it. */
export function addStep(manager: AgentsManager): SignInStep {
  const waiting = manager.overview.accounts.map(row => manager.account(row.id)).filter(account => account?.signIn && !signInEnded(account.signIn) && !account.account.login).at(-1)
  return waiting ? { step: 'attempt', id: waiting.signIn!.id } : { step: 'choose' }
}

/** What an attempt waits for, or why it did not work. `url` is the page to open, if there is one.
 *  `sameAs` is the name of the account that is here already. */
export function signInWords(attempt: AgentSignIn, url: string | undefined, sameAs: string | undefined, t: (text: string, values?: Record<string, string>) => string) {
  const waits = attempt.state === 'installing' ? t('Installing {name}…', { name: cliNames[attempt.cli] ?? attempt.cli }) : attempt.state === 'checking' ? t('Checking the sign-in…')
    : attempt.state !== 'waiting' ? '' : !url ? t('Preparing the sign-in page…') : attempt.needsCode ? '' : t('Waiting for you to finish on that page…')
  const failed = attempt.state === 'expired' ? t('This sign-in took too long and has ended.') : attempt.state !== 'failed' ? ''
    : attempt.reason === 'already_signed_in' ? sameAs ? t('This account is already here as {name}.', { name: sameAs }) : t('This account is already here.')
    : attempt.reason === 'cancelled' ? t('The sign-in was cancelled.') : attempt.error || t('The sign-in did not work.')
  return { waits, failed }
}

/** Begins a sign-in, with the question that OpenCode needs first. */
export function useBeginSignIn(onStep: (step: SignInStep) => void, explain: (error: unknown) => string) {
  const manager = useAgents()!
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  async function begin(work: () => Promise<string>) {
    setBusy(true); setError('')
    try { onStep({ step: 'attempt', id: await work() }) }
    catch (failure) { setError(explain(failure)) }
    finally { setBusy(false) }
  }
  return {
    busy, error,
    add(cli: AgentCLIId, login: AgentLogin = {}) { void begin(() => manager.addAccount({ cli, ...login })) },
    choose(cli: AgentCLIId) { if (cli === 'opencode') onStep({ step: 'service' }); else this.add(cli) },
    again({ account }: AgentAccount, login?: AgentLogin) {
      if (account.cli === 'opencode' && !login) onStep({ step: 'service', account: account.id })
      else void begin(() => manager.signInAgain(account.id, login))
    },
  }
}
