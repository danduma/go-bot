import { useCallback, useEffect, useMemo, useState } from 'react'
import { ExternalLink } from 'lucide-react'
import { channelsAPI, connectionsAPI, pairing, replyLabels, type Channel, type ChannelConnection, type ChannelMessage, type Channels as Data, type ChannelService, type Connection } from '../api/connections'
import { useLocale } from '../locale'
import { RemoveButton, Row, Steps, useChange, usePolled } from './Connections'

export function Channels({ userId }: { userId: string }) {
  const { t } = useLocale()
  const load = useCallback(async (signal: AbortSignal) => {
    const [channels, accounts] = await Promise.all([channelsAPI(userId).list(signal), connectionsAPI(userId).list(signal).catch(() => undefined)])
    return { channels, accounts: accounts?.connections ?? [] }
  }, [userId])
  const { data, failed, reload } = usePolled(load)
  const [open, setOpen] = useState<string>(), [adding, setAdding] = useState<string>()
  const toggle = (id: string) => setOpen(open === id ? undefined : id)
  return <div className="provider-settings">
    <div className="provider-settings-intro">
      <h2 className="settings-section-title">{t('Channels')}</h2>
      <p className="model-muted">{t('Let Kami take part in group chats on your behalf. When someone adds it to a group, it asks you privately what you want it to do there. Until you answer, it stays out of the conversation.')}</p>
    </div>
    {failed && <p className="account-error" role="alert">{t('Could not load channels.')}</p>}
    {!data && !failed && <p role="status">{t('Loading channels…')}</p>}
    {data && <>
      {data.channels.connections.length > 0 && <ul className="provider-list" aria-label={t('Connected bots')}>
        {data.channels.connections.map(connection => <Bot key={connection.id} user={userId} data={data.channels} accounts={data.accounts} connection={connection} open={open} onToggle={toggle} reload={reload} />)}
      </ul>}
      <h3 className="connection-heading">{t('Add a bot')}</h3>
      <ul className="provider-list">
        {data.channels.services.map(service => <li className="provider-row" key={service.id}>
          <Row title={service.name} text={t('Private chat with you, and groups you add it to')} expanded={adding === service.id} label={t('Set up {name}', { name: service.name })} action={t('Set up')} onToggle={() => setAdding(adding === service.id ? undefined : service.id)} />
          {adding === service.id && <AddBot user={userId} service={service} reload={reload} onAdded={() => setAdding(undefined)} />}
        </li>)}
      </ul>
    </>}
  </div>
}

function AddBot({ user, service, reload, onAdded }: { user: string; service: ChannelService; reload: () => void; onAdded: () => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload), [tokens, setTokens] = useState<Record<string, string>>({})
  return <form className="model-form provider-form" onSubmit={event => {
    event.preventDefault()
    void change(async () => { await channelsAPI(user).add({ service: service.id, tokens }); onAdded() })
  }}><fieldset disabled={busy}>
    <Steps steps={service.steps} help={service.help} />
    <Tokens service={service} tokens={tokens} onChange={setTokens} />
    {error && <p className="account-error" role="alert">{error}</p>}
    <button type="submit" className="account-submit">{t(busy ? 'Connecting…' : 'Connect')}</button>
  </fieldset></form>
}

function Tokens({ service, tokens, onChange }: { service: ChannelService; tokens: Record<string, string>; onChange: (tokens: Record<string, string>) => void }) {
  const { t } = useLocale()
  return <>{service.tokens.map(token => <label key={token.id}>{t(token.label)}<input type="password" required autoComplete="off" maxLength={4096} placeholder={token.placeholder}
    value={tokens[token.id] ?? ''} onChange={event => onChange({ ...tokens, [token.id]: event.target.value.trim() })} /></label>)}</>
}

function Bot({ user, data, accounts, connection, open, onToggle, reload }: { user: string; data: Data; accounts: Connection[]; connection: ChannelConnection; open?: string; onToggle: (id: string) => void; reload: () => void }) {
  const { t } = useLocale(), api = useMemo(() => channelsAPI(user), [user]), { busy, error, change } = useChange(reload)
  const service = data.services.find(service => service.id === connection.service)
  const [persona, setPersona] = useState(connection.persona), [tokens, setTokens] = useState<Record<string, string>>({})
  const update = (input: Parameters<typeof api.updateConnection>[1]) => change(() => api.updateConnection(connection.id, input))
  const status = !connection.enabled ? t('Turned off') : connection.status === 'connected' ? t('Connected') : connection.status === 'error' ? t('Needs attention') : t('Connecting…')
  const name = [service?.name, connection.username].filter(Boolean).join(' ')
  const { command, link } = pairing(connection)
  return <li className="provider-row">
    <Row title={name} text={<>{status}{connection.ownerName && <> · {t('You are {name}', { name: connection.ownerName })}</>}</>} expanded={open === connection.id} label={t('Edit {name}', { name })} action={t('Edit')} onToggle={() => onToggle(connection.id)} />
    {connection.error && <p className="account-error" role="alert">{t(connection.error)}</p>}
    {connection.warning === 'telegram_privacy_mode' && <p className="model-muted" role="status">{t('In groups, Telegram shows this bot only messages that mention it or reply to it. To change that, write /setprivacy to @BotFather, choose Disable, and add the bot to the group again.')}</p>}
    {error && <p className="account-error" role="alert">{error}</p>}
    {connection.enabled && !connection.ownerId && connection.pairCode && <div className="channel-pair">
      <p>{t('Show Kami which account is yours. Send the bot this message in a private chat:')} <code className="connection-code">{command}</code></p>
      {link && <p><a className="provider-doc-link" href={link} target="_blank" rel="noreferrer">{t('Open the chat')}<ExternalLink size={13} aria-hidden="true" /></a></p>}
    </div>}
    {open === connection.id && <div className="model-form provider-form"><fieldset disabled={busy}>
      <form onSubmit={event => { event.preventDefault(); void update({ persona }) }}>
        <label>{t('How it behaves everywhere')}<textarea rows={3} maxLength={8000} value={persona} placeholder={t('For example: keep answers short and answer in the language of the group.')} onChange={event => setPersona(event.target.value)} /></label>
        {persona !== connection.persona && <div className="model-settings-actions"><button type="submit" className="model-secondary">{t('Save')}</button></div>}
      </form>
      <div className="connection-checks">
        <label><input type="checkbox" checked={connection.enabled} onChange={() => { void update({ enabled: !connection.enabled }) }} /><span>{t('Turned on')}</span></label>
        <label><input type="checkbox" checked={connection.guests} onChange={() => { void update({ guests: !connection.guests }) }} /><span>{t('Other people may write to it privately')}<small>{t('Each person gets a separate chat, which waits for your instructions like a group does.')}</small></span></label>
      </div>
      {service && <details><summary>{t('Replace the credentials')}</summary><form onSubmit={event => { event.preventDefault(); void update({ tokens }).then(saved => { if (saved) setTokens({}) }) }}>
        <Tokens service={service} tokens={tokens} onChange={setTokens} /><button type="submit" className="model-secondary">{t('Save')}</button></form></details>}
      <div className="model-settings-actions">
        {connection.ownerId && <button type="button" className="model-secondary" onClick={() => { void update({ unpair: true }) }}>{t('Pair another account')}</button>}
        <RemoveButton busy={busy} warning={t('This disconnects the bot and deletes its chats, instructions and files from Kami.')} onRemove={() => { void change(() => api.removeConnection(connection.id)) }} />
      </div>
    </fieldset></div>}
    <ul className="channel-list">{data.channels.filter(channel => channel.connectionId === connection.id && !channel.owner).map(channel =>
      <Chat key={channel.id} user={user} channel={channel} accounts={accounts} expanded={open === channel.id} onToggle={() => onToggle(channel.id)} reload={reload} />)}</ul>
  </li>
}

function Chat({ user, channel, accounts, expanded, onToggle, reload }: { user: string; channel: Channel; accounts: Connection[]; expanded: boolean; onToggle: () => void; reload: () => void }) {
  const { t, language } = useLocale(), api = useMemo(() => channelsAPI(user), [user]), { busy, error, change } = useChange(reload)
  const [instructions, setInstructions] = useState(channel.instructions), [touched, setTouched] = useState(false), [messages, setMessages] = useState<ChannelMessage[]>()
  // Kami may save the owner's answer from a chat while this page is open.
  useEffect(() => { if (!touched) setInstructions(channel.instructions) }, [channel.instructions, touched])
  const granted = channel.grants.connectors ?? []
  const update = (input: Parameters<typeof api.update>[1]) => change(() => api.update(channel.id, input))
  const status = channel.status === 'pending' ? t('Waiting for your instructions') : channel.status === 'muted' ? t('Muted') : t(replyLabels[channel.reply])
  return <li className="provider-row">
    <Row title={channel.name} text={status} expanded={expanded} label={t('Edit {name}', { name: channel.name })} action={t(channel.status === 'pending' ? 'Instruct' : 'Edit')} onToggle={onToggle} />
    {error && <p className="account-error" role="alert">{error}</p>}
    {expanded && <div className="model-form provider-form"><fieldset disabled={busy}>
      <form onSubmit={event => { event.preventDefault(); void update({ instructions }).then(saved => { if (saved) setTouched(false) }) }}>
        <label>{t('What should Kami do here?')}<textarea rows={4} maxLength={8000} value={instructions} placeholder={t('For example: answer questions about the launch, and tell me when someone needs a decision from me.')} onChange={event => { setTouched(true); setInstructions(event.target.value) }} /></label>
        {(touched || channel.status === 'pending') && <div className="model-settings-actions"><button type="submit" className="account-submit" disabled={!instructions.trim()}>{t('Save instructions')}</button></div>}
      </form>
      <label>{t('Whom it answers')}<select value={channel.reply} onChange={event => { void update({ reply: event.target.value as Channel['reply'] }) }}>
        {(Object.keys(replyLabels) as Channel['reply'][]).map(reply => <option key={reply} value={reply}>{t(replyLabels[reply])}</option>)}</select></label>
      <div className="connection-checks" role="group" aria-label={t('What it may use here')}><strong>{t('What it may use here')}</strong>
        <p className="model-muted">{t('Everyone in this chat can get Kami to use and repeat what you turn on.')}</p>
        <label><input type="checkbox" checked={channel.grants.memory} onChange={() => { void update({ grants: { ...channel.grants, memory: !channel.grants.memory } }) }} /><span>{t('Your memory and past chats')}</span></label>
        <label><input type="checkbox" checked={channel.grants.computer} onChange={() => { void update({ grants: { ...channel.grants, computer: !channel.grants.computer } }) }} /><span>{t('Files and commands on the Host')}<small>{t('Commands can read everything on the Host, including your other data.')}</small></span></label>
        {accounts.map(account => <label key={account.id}><input type="checkbox" checked={granted.includes(account.id)} onChange={() => { void update({ grants: { ...channel.grants, connectors: granted.includes(account.id) ? granted.filter(id => id !== account.id) : [...granted, account.id] } }) }} />
          <span>{account.name}{account.account && ' · ' + account.account}<small>{t(account.method === 'signin' ? 'With all its tools, including those that make changes' : 'Only to look things up')}</small></span></label>)}
      </div>
      <details onToggle={event => { if (event.currentTarget.open) void api.messages(channel.id).then(page => setMessages(page.messages ?? []), () => setMessages([])) }}><summary>{t('Recent messages')}</summary>
        {messages && (messages.length ? <ul className="channel-messages">{messages.map(message => <li key={message.seq}><strong>{message.senderName}</strong><time dateTime={message.at}>{new Date(message.at).toLocaleString(language, { dateStyle: 'short', timeStyle: 'short' })}</time>{message.text}</li>)}</ul> : <p className="model-muted">{t('No messages yet.')}</p>)}
      </details>
      <div className="model-settings-actions">
        {channel.status !== 'pending' && <button type="button" className="model-secondary" onClick={() => { void update({ status: channel.status === 'muted' ? 'active' : 'muted' }) }}>{t(channel.status === 'muted' ? 'Unmute' : 'Mute')}</button>}
        <RemoveButton busy={busy} warning={t('This deletes the messages, instructions and files of this chat from Kami. A new message there starts it again.')} onRemove={() => { void change(() => api.remove(channel.id)) }} />
      </div>
    </fieldset></div>}
  </li>
}
