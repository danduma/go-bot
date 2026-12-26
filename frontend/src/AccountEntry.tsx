import { useState, type CSSProperties, type FormEvent } from 'react'
import { LanguagePicker, useLocale } from './locale'
import { Eye, EyeOff, Server } from 'lucide-react'
import { registerAccount, signIn, type SignIn } from './api/controller'
import { signInError } from './signInError'
import type { SavedAccount } from './savedAccount'
import { ChiefBit } from './bots/Bit'
import { COLOURS } from './bots/bits'
import { useChief } from './bots/ChiefContext'
import { ThemeToggle } from './layout/Theme'
import { platform } from './platform'
import './styles/account.css'

/** Accounts are created on the server's web page. The desktop app only signs in to existing ones.
 *  `saved` is an account this device is still signed in to. `lastName` was signed out by the server. */
export function AccountEntry({ saved, lastName, onOpen }: { saved?: SavedAccount; lastName?: string; onOpen: (account: SignIn, created: boolean) => void }) {
  const { t } = useLocale()
  const { look } = useChief()
  const [another, setAnother] = useState(false)
  const [create, setCreate] = useState(false)
  const [name, setName] = useState(lastName ?? '')
  const [password, setPassword] = useState('')
  const [shown, setShown] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(lastName ? 'You were signed out. Sign in again.' : '')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    setBusy(true)
    try { onOpen(await (create ? registerAccount : signIn)(name, password), create) }
    catch (error) { setError(signInError(error)) }
    finally { setBusy(false) }
  }

  const resume = saved && !another ? saved : undefined
  // Kami waves hello, follows along while you type, and droops when it goes wrong.
  const mood = busy ? 'working' : error ? 'blocked' : name || password ? 'thinking' : 'waiting'
  return (
    <main className="account-page" style={{ '--stage': COLOURS[look.colour][0] } as CSSProperties}>
      <div className="account-preferences"><ThemeToggle /><LanguagePicker /></div>
      <div className="account-kami"><ChiefBit state={mood} size={190} /></div>
      <form className="account-card" onSubmit={submit}>
        <h1>{create ? t('Create an account') : t('Sign in to Kami')}</h1>
        <p className="account-server"><Server size={15} aria-hidden="true" /><span>{t('Server')}</span><strong>{new URL(platform.origin()).host}</strong></p>
        {resume ? <button className="account-submit" type="button" onClick={() => onOpen(resume, false)}>{t('Continue as {name}', { name: resume.userId })}</button>
          : <fieldset disabled={busy}>
            <label>{t('Account name')}
              <input name="username" autoComplete="username" autoCapitalize="none" spellCheck={false}
                required pattern="[a-z0-9][a-z0-9_\x2d]{0,63}" value={name} onChange={event => { setName(event.target.value); setError('') }}
                title={t('Use 1–64 lowercase letters, digits, underscores or hyphens. Start with a letter or digit.')} />
            </label>
            <div className="account-password">
              <label htmlFor="account-password">{t('Password')}</label>
              <input id="account-password" name="password" type={shown ? 'text' : 'password'} autoComplete={create ? 'new-password' : 'current-password'}
                required minLength={create ? 8 : undefined} maxLength={256} value={password} onChange={event => { setPassword(event.target.value); setError('') }} />
              <button className="icon-button" type="button" aria-label={t(shown ? 'Hide password' : 'Show password')} onClick={() => setShown(!shown)}>{shown ? <EyeOff size={17} /> : <Eye size={17} />}</button>
              {create && <small>{t('At least 8 characters')}</small>}
            </div>
            <button className="account-submit" type="submit">{busy ? create ? t('Creating account…') : t('Signing in…') : create ? t('Create account') : t('Sign in')}</button>
          </fieldset>}
        <p className="account-error" role="alert">{error && t(error, { name })}</p>
        {(resume || !platform.desktop) && <button className="account-switch" type="button" disabled={busy} onClick={() => {
          if (resume) setAnother(true)
          else { setCreate(!create); setError('') }
        }}>{resume ? t('Use another account') : create ? t('I already have an account') : t('Create an account')}</button>}
      </form>
    </main>
  )
}
