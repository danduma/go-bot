import { effortNames, efforts, type ReasoningEffort } from '../../../../frontend/src/settings/effort'
import { useEffect, useMemo, useRef, useState } from 'react'
import { MoreHorizontal, Pencil, Trash2 } from 'lucide-react'
import { useLocale } from '../locale'
import { request, type ModelEndpoint } from '../api/controller'
import { AuthorizationDialog } from '../extensions/Authorizations'
import { chatGPTModelSelection, chatGPTStatuses, saveChatGPT, type ModelRequest } from './modelOAuth'
import { useModelAuthorization } from './useModelAuthorization'
import { useChatGPTModels } from '../../../../frontend/src/settings/useChatGPTModels'

export function ChatGPTConnection({ userId, id, endpoint, isDefault, defaultEffort = 'medium', hasMultipleConnections, onChange, onRemove, onDefault }: {
  userId: string; id: string; endpoint: ModelEndpoint; isDefault: boolean; defaultEffort?: ReasoningEffort; hasMultipleConnections: boolean
  onChange: () => void; onRemove: () => void; onDefault: () => void
}) {
  const { t } = useLocale()
  const send = useMemo<ModelRequest>(() => (path, options) => request(path, options, userId), [userId])
  const state = useModelAuthorization(send, onChange)
  const connected = endpoint.connectionStatus === 'connected'
  const catalog = useChatGPTModels(send, id, connected, onChange)
  const entry = state.entries.find(entry => entry.key === id)
  const [error, setError] = useState(''), [saving, setSaving] = useState(false)
  const [name, setName] = useState(endpoint.name), [renaming, setRenaming] = useState(false)
  const [menuOpen, setMenuOpen] = useState(false)
  const menu = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  const busy = state.busy || saving
  const selected = endpoint.models[0] ?? ''
  useEffect(() => { setName(endpoint.name) }, [endpoint.name])
  useEffect(() => {
    if (!menuOpen) return
    menu.current?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus()
    const outside = (event: PointerEvent) => { if (!menu.current?.contains(event.target as Node)) setMenuOpen(false) }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { setMenuOpen(false); trigger.current?.focus() } }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape) }
  }, [menuOpen])

  async function save(value: Parameters<typeof saveChatGPT>[2]) {
    setSaving(true); setError('')
    try {
      await saveChatGPT(send, id, value)
      setRenaming(false)
      onChange()
    } catch { setError('Could not save the ChatGPT connection. Try again.') }
    finally { setSaving(false) }
  }

  return <section className="model-card">
    <header>
      <div><h2>{endpoint.name} {isDefault && <span className="model-default">{t('Default endpoint')}</span>}</h2>
        <p className="model-muted">{t('ChatGPT plan')} · {t(chatGPTStatuses[endpoint.connectionStatus ?? 'not_connected'])}{endpoint.accountLabel && <> · {endpoint.accountLabel}</>}</p>
      </div>
      <div className="model-more" ref={menu} onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setMenuOpen(false) }}>
        <button ref={trigger} type="button" className="model-more-button" aria-label={t('More options')} aria-haspopup="menu" aria-expanded={menuOpen} disabled={busy} onClick={() => setMenuOpen(!menuOpen)}><MoreHorizontal size={20} /></button>
        {menuOpen && <div className="model-action-menu" role="menu" aria-label={t('More options')}>
          <button type="button" role="menuitem" onClick={() => { setMenuOpen(false); setRenaming(true) }}><Pencil size={16} />{t('Edit')}</button>
          <button type="button" role="menuitem" className="danger" onClick={() => { setMenuOpen(false); onRemove() }}><Trash2 size={16} />{t('Remove')}</button>
        </div>}
      </div>
    </header>
    {renaming && <form className="model-form model-connection-form" onSubmit={event => { event.preventDefault(); void save({ name: name.trim() }) }}>
      <label>{t('Name')}<input value={name} autoFocus required maxLength={128} onChange={event => setName(event.target.value)} /></label>
      <div className="model-settings-actions"><button className="account-submit" disabled={busy}>{t('Save')}</button><button className="model-secondary" type="button" disabled={saving} onClick={() => { setName(endpoint.name); setRenaming(false) }}>{t('Cancel')}</button></div>
    </form>}
    {connected && <div className="model-form model-connection-form">
      <label>{t('Choose a ChatGPT model')}<select aria-label={t('Choose a ChatGPT model')} value={selected} disabled={busy || catalog.loading || !catalog.models.length} onChange={event => { void save({ models: chatGPTModelSelection(event.target.value, catalog.models) }) }}>
        <option value="" disabled>{t('Choose a ChatGPT model')}</option>
        {selected && !catalog.models.some(model => model.slug === selected) && <option value={selected}>{selected}</option>}
        {catalog.models.map(model => <option key={model.slug} value={model.slug}>{model.display_name || model.slug}</option>)}
      </select></label>
      <label>{t('Default effort')}<select value={endpoint.reasoningEffort || defaultEffort} disabled={busy} onChange={event => { void save({ reasoningEffort: event.target.value }) }}>
        {efforts.map(value => <option key={value} value={value}>{t(effortNames[value])}</option>)}
      </select></label>
      {catalog.loading && <p className="model-muted" role="status">{t('Loading…')}</p>}
      {catalog.error && <div className="model-load-error"><p className="account-error" role="alert">{t(catalog.error)}</p><button className="model-secondary" type="button" disabled={catalog.loading || busy} onClick={catalog.retry}>{t('Retry')}</button></div>}
    </div>}
    {connected && !endpoint.planUsageNoticeAcknowledged && <div className="extension-auth-notice" role="status"><p>{t("You're using your ChatGPT plan. Manage its usage in ChatGPT settings.")}</p><button className="model-secondary" disabled={busy} onClick={() => { void save({ planUsageNoticeAcknowledged: true }) }}>{t('Got it')}</button></div>}
    {(!connected || (hasMultipleConnections && !!selected && !isDefault)) && <div className="model-settings-actions">
      {!connected && <button className="account-submit" type="button" disabled={busy} onClick={() => { if (entry?.inFlight && entry.attemptId) void state.open(entry.attemptId); else void state.start(id, 'chatgpt') }}>{t(entry?.inFlight ? 'Continue authorization' : endpoint.connectionStatus === 'not_connected' || !endpoint.connectionStatus ? 'Continue with ChatGPT' : 'Reconnect')}</button>}
      {connected && hasMultipleConnections && !!selected && !isDefault && <button className="model-secondary" type="button" disabled={busy} onClick={onDefault}>{t('Set as default')}</button>}
    </div>}
    {(error || state.error) && <p className="account-error" role="alert">{t(error || state.error)}</p>}
    {state.attempt && <AuthorizationDialog state={state} model />}
  </section>
}
