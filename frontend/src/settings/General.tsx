import { useEffect, useRef } from 'react'
import { LogOut, Power } from 'lucide-react'
import { ThemeChoice } from '../layout/Theme'
import { useLocale } from '../locale'
import { Language } from './Language'
import { PhonePairing } from './PhonePairing'

export type AccountActions = { ready: boolean; stopping: boolean; error: string; onSignOut: () => void; onStop: () => void }

export function General({ userId, phone, account }: { userId: string; /** Opens at the part about the phone. */ phone: boolean; account: AccountActions }) {
  const { t } = useLocale(), pairing = useRef<HTMLDivElement>(null)
  useEffect(() => { if (phone) pairing.current?.scrollIntoView({ block: 'start' }) }, [phone])
  return <div className="settings-general">
    <Language />
    <section><h2 className="settings-section-title">{t('Appearance')}</h2><ThemeChoice /></section>
    <div ref={pairing}><PhonePairing userId={userId} /></div>
    <section><h2 className="settings-section-title">{t('Account')}</h2>
      <p className="model-muted">{userId}</p>
      <div className="model-settings-actions">
        <button type="button" className="model-secondary" onClick={account.onSignOut}><LogOut size={16} />{t('Sign out')}</button>
        <button type="button" className="model-secondary danger" disabled={!account.ready || account.stopping} onClick={account.onStop}><Power size={16} />{t(account.stopping ? 'Stopping Host…' : 'Stop Host')}</button>
      </div>
      {account.error && <p className="feedback" role="alert">{t(account.error)}</p>}
    </section>
  </div>
}
