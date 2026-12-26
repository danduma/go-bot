import { useEffect, useMemo, useState } from 'react'
import qrcode from 'qrcode-generator'
import { createPairing, type Pairing } from '../api/controller'
import { copyMarkdown } from '../chat/MarkdownText'
import { useLocale } from '../locale'
import { platform } from '../platform'
import { onlyThisComputer, pairingText, phoneAddress } from './pairing'

// Scanners need this much empty space around the code.
const margin = 4

function QRCode({ text, label }: { text: string; label: string }) {
  const { size, path } = useMemo(() => {
    const code = qrcode(0, 'M')
    code.addData(text)
    code.make()
    const count = code.getModuleCount()
    let path = ''
    for (let row = 0; row < count; row++) for (let column = 0; column < count; column++) {
      if (code.isDark(row, column)) path += `M${column + margin} ${row + margin}h1v1h-1z`
    }
    return { size: count + 2 * margin, path }
  }, [text])
  return <svg className="phone-qr" role="img" aria-label={label} viewBox={`0 0 ${size} ${size}`} shapeRendering="crispEdges">
    <rect width={size} height={size} fill="#fff" /><path d={path} fill="#000" />
  </svg>
}

export function PhonePairing({ userId }: { userId: string }) {
  const { t } = useLocale()
  const current = platform.origin()
  const [typed, setTyped] = useState(() => onlyThisComputer(current) ? '' : current)
  const [pairing, setPairing] = useState<Pairing>()
  const [left, setLeft] = useState(0)
  const [expired, setExpired] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [copy, setCopy] = useState('Copy')
  const address = phoneAddress(typed, current)
  const text = pairing && address && pairingText(address, pairing.code)

  useEffect(() => {
    if (!pairing) return
    const tick = () => {
      const seconds = Math.ceil((Date.parse(pairing.expiresAt) - Date.now()) / 1000)
      setLeft(seconds)
      if (seconds <= 0) { setPairing(undefined); setExpired(true) }
    }
    tick()
    const timer = window.setInterval(tick, 1000)
    return () => window.clearInterval(timer)
  }, [pairing])
  useEffect(() => setCopy('Copy'), [text])

  async function create() {
    setBusy(true); setError(''); setExpired(false); setPairing(undefined)
    try { setPairing(await createPairing(userId)) }
    catch { setError('Could not create a code. Try again.') }
    finally { setBusy(false) }
  }

  return <section className="phone-pairing">
    <div className="provider-settings-intro">
      <h2 className="settings-section-title">{t('Connect phone')}</h2>
      <p className="model-muted">{t('Sign in to the Kami app on your phone without typing your password. Scan the code with the app, or copy it there as text.')}</p>
    </div>
    <form className="model-form" onSubmit={event => { event.preventDefault(); void create() }}>
      <label>{t('Server address')}<input inputMode="url" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={300} placeholder="https://kami.example.com" value={typed} onChange={event => setTyped(event.target.value)} /></label>
      {address ? <p className="model-muted">{t('Your phone will connect to {address}.', { address })}</p>
        : typed.trim() && <p className="account-error" role="alert">{t('Enter an address such as https://kami.example.com or 192.168.1.20:8080.')}</p>}
      {onlyThisComputer(address ?? (typed.trim() ? '' : current)) ? <p className="model-muted">{t('You opened Kami at an address that only works on this computer. Enter one that your phone can reach, such as this computer’s Tailscale name or its address in your Wi-Fi network.')}</p>
        : address?.startsWith('http:') && <p className="model-muted">{t('This address is not encrypted. Use it only over Tailscale or in a network you trust.')}</p>}
      <p className="phone-warning"><strong>{t('Anyone who uses this code gets full access to your account. Show it only to your own phone. It works once and expires after five minutes.')}</strong></p>
      <button type="submit" className="account-submit" disabled={busy || !address}>{t(busy ? 'Creating code…' : pairing || expired ? 'Create new code' : 'Create code')}</button>
    </form>
    {error && <p className="account-error" role="alert">{t(error)}</p>}
    {expired && <p role="status">{t('This code has expired. Create a new one.')}</p>}
    {text && <div className="phone-code">
      <QRCode text={text} label={t('Code to scan with your phone')} />
      <p className="model-muted">{t('Expires in {time}', { time: `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}` })}</p>
      <label>{t('Code as text')}<textarea readOnly rows={4} aria-label={t('Code as text')} spellCheck={false} value={text} onFocus={event => event.target.select()} /></label>
      <button type="button" className="model-secondary" onClick={() => void copyMarkdown(text).then(() => setCopy('Copied'), () => setCopy('Copy failed. Try again.'))}>{t(copy)}</button>
    </div>}
  </section>
}
