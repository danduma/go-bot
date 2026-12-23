import { useCallback, useEffect, useMemo, useState } from 'react'
import { Text, View } from 'react-native'
import { channelCalls, connectionCalls, pairing, replyLabels, type Channel, type ChannelConnection, type ChannelMessage, type ChannelService, type Channels as Data, type Connection } from '../../../frontend/src/api/connectionCalls'
import type { Controller } from '../api'
import { Choice } from '../extensions/Choice'
import { Fold, TextAction, Toggle } from '../extensions/shared'
import { useLocale } from '../locale'
import { Button, Field, Hint, ink, Panel, s, SheetScroll } from '../ui'
import { Card, Link, Remove, sender, Steps, useChange, usePolled } from './shared'

type Calls = ReturnType<typeof channelCalls>
const replyOptions = (Object.keys(replyLabels) as Channel['reply'][]).map(value => ({ value, label: replyLabels[value] }))

export function Channels({ api }: { api: Controller }) {
  const { t } = useLocale(), calls = useMemo(() => channelCalls(sender(api)), [api])
  const { data, failed, reload } = usePolled(useCallback(async (signal: AbortSignal) => {
    const [channels, accounts] = await Promise.all([calls.list(signal), connectionCalls(sender(api)).list(signal).catch(() => undefined)])
    return { channels, accounts: accounts?.connections ?? [] }
  }, [api, calls]))
  const [open, setOpen] = useState<string>(), toggle = (id: string) => setOpen(open === id ? undefined : id)
  return <SheetScroll>
    <Hint>{t('Let Kami take part in group chats on your behalf. When someone adds it to a group, it asks you privately what you want it to do there. Until you answer, it stays out of the conversation.')}</Hint>
    <Hint error>{failed ? t('Could not load channels.') : undefined}</Hint>
    {!data && !failed && <Hint>{t('Loading channels…')}</Hint>}
    {data && <>
      {data.channels.connections.map(connection => <View key={connection.id} style={{ gap: 10 }}>
        <Bot calls={calls} data={data.channels} connection={connection} open={open === connection.id} onToggle={() => toggle(connection.id)} reload={reload} />
        {data.channels.channels.filter(channel => channel.connectionId === connection.id && !channel.owner).map(channel => <View key={channel.id} style={{ marginLeft: 16 }}>
          <Chat calls={calls} channel={channel} accounts={data.accounts} open={open === channel.id} onToggle={() => toggle(channel.id)} reload={reload} /></View>)}
      </View>)}
      <Text accessibilityRole="header" style={[s.body, { fontWeight: '600', marginTop: 10 }]}>{t('Add a bot')}</Text>
      {data.channels.services.map(service => <Card key={service.id} title={service.name} text={t('Private chat with you, and groups you add it to')} open={open === 'add/' + service.id} onToggle={() => toggle('add/' + service.id)}>
        <AddBot calls={calls} service={service} reload={reload} onAdded={() => setOpen(undefined)} />
      </Card>)}
    </>}
  </SheetScroll>
}

function Tokens({ service, tokens, onChange }: { service: ChannelService; tokens: Record<string, string>; onChange: (tokens: Record<string, string>) => void }) {
  const { t } = useLocale()
  return <>{service.tokens.map(token => <Field key={token.id} label={t(token.label)} secureTextEntry maxLength={4096} placeholder={token.placeholder} value={tokens[token.id] ?? ''} onChangeText={value => onChange({ ...tokens, [token.id]: value.trim() })} />)}</>
}

function AddBot({ calls, service, reload, onAdded }: { calls: Calls; service: ChannelService; reload: () => void; onAdded: () => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload), [tokens, setTokens] = useState<Record<string, string>>({})
  return <><Steps steps={service.steps} help={service.help} /><Tokens service={service} tokens={tokens} onChange={setTokens} /><Hint error>{error}</Hint>
    <Button primary label={t(busy ? 'Connecting…' : 'Connect')} busy={busy} disabled={service.tokens.some(token => !tokens[token.id])} onPress={() => { void change(async () => { await calls.add({ service: service.id, tokens }); onAdded() }) }} /></>
}

function Bot({ calls, data, connection, open, onToggle, reload }: { calls: Calls; data: Data; connection: ChannelConnection; open: boolean; onToggle: () => void; reload: () => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload), service = data.services.find(service => service.id === connection.service)
  const [persona, setPersona] = useState(connection.persona), [tokens, setTokens] = useState<Record<string, string>>({})
  const update = (input: Parameters<Calls['updateConnection']>[1]) => change(() => calls.updateConnection(connection.id, input))
  const status = !connection.enabled ? t('Turned off') : connection.status === 'connected' ? t('Connected') : connection.status === 'error' ? t('Needs attention') : t('Connecting…')
  const { command, link } = pairing(connection)
  return <Card title={[service?.name, connection.username].filter(Boolean).join(' ')} text={status + (connection.ownerName ? ' · ' + t('You are {name}', { name: connection.ownerName }) : '')} open={open} onToggle={onToggle} below={<>
    <Hint error>{error || (connection.error ? t(connection.error) : undefined)}</Hint>
    {connection.warning === 'telegram_privacy_mode' && <Hint>{t('In groups, Telegram shows this bot only messages that mention it or reply to it. To change that, write /setprivacy to @BotFather, choose Disable, and add the bot to the group again.')}</Hint>}
    {connection.enabled && !connection.ownerId && !!connection.pairCode && <Panel style={{ backgroundColor: '#f1f2f3' }}><Text style={s.meta}>{t('Show Kami which account is yours. Send the bot this message in a private chat:')}</Text><Text selectable style={[s.body, { fontFamily: 'monospace' }]}>{command}</Text>{link && <Link label="Open the chat" url={link} />}</Panel>}
  </>}>
    <Field label={t('How it behaves everywhere')} multiline autoCapitalize="sentences" maxLength={8000} value={persona} onChangeText={setPersona} placeholder={t('For example: keep answers short and answer in the language of the group.')} />
    {persona !== connection.persona && <Button label={t('Save')} busy={busy} onPress={() => { void update({ persona }) }} />}
    <Toggle label="Turned on" checked={connection.enabled} disabled={busy} onChange={enabled => { void update({ enabled }) }} />
    <View><Toggle label="Other people may write to it privately" checked={connection.guests} disabled={busy} onChange={guests => { void update({ guests }) }} /><Text style={s.meta}>{t('Each person gets a separate chat, which waits for your instructions like a group does.')}</Text></View>
    {service && <Fold label="Replace the credentials"><Tokens service={service} tokens={tokens} onChange={setTokens} /><Button label={t('Save')} busy={busy} disabled={service.tokens.some(token => !tokens[token.id])} onPress={() => { void update({ tokens }).then(saved => { if (saved) setTokens({}) }) }} /></Fold>}
    {connection.ownerId && <TextAction label="Pair another account" disabled={busy} onPress={() => { void update({ unpair: true }) }} />}
    <Remove busy={busy} warning="This disconnects the bot and deletes its chats, instructions and files from Kami." onRemove={() => { void change(() => calls.removeConnection(connection.id)) }} />
  </Card>
}

function Chat({ calls, channel, accounts, open, onToggle, reload }: { calls: Calls; channel: Channel; accounts: Connection[]; open: boolean; onToggle: () => void; reload: () => void }) {
  const { t } = useLocale(), { busy, error, change } = useChange(reload)
  const [instructions, setInstructions] = useState(channel.instructions), [touched, setTouched] = useState(false)
  // Kami may save the owner's answer from a chat while this page is open.
  useEffect(() => { if (!touched) setInstructions(channel.instructions) }, [channel.instructions, touched])
  const update = (input: Parameters<Calls['update']>[1]) => change(() => calls.update(channel.id, input))
  const granted = channel.grants.connectors ?? [], grant = (grants: Partial<Channel['grants']>) => { void update({ grants: { ...channel.grants, ...grants } }) }
  const status = channel.status === 'pending' ? t('Waiting for your instructions') : channel.status === 'muted' ? t('Muted') : t(replyLabels[channel.reply])
  return <Card title={channel.name} text={status} open={open} onToggle={onToggle} below={<Hint error>{error}</Hint>}>
    <Field label={t('What should Kami do here?')} multiline autoCapitalize="sentences" maxLength={8000} value={instructions} onChangeText={value => { setTouched(true); setInstructions(value) }} placeholder={t('For example: answer questions about the launch, and tell me when someone needs a decision from me.')} />
    {(touched || channel.status === 'pending') && <Button primary label={t('Save instructions')} busy={busy} disabled={!instructions.trim()} onPress={() => { void update({ instructions }).then(saved => { if (saved) setTouched(false) }) }} />}
    <Choice label="Whom it answers" value={channel.reply} options={replyOptions} disabled={busy} onChange={reply => { void update({ reply }) }} />
    <View><Text style={s.caption}>{t('What it may use here')}</Text><Text style={s.meta}>{t('Everyone in this chat can get Kami to use and repeat what you turn on.')}</Text>
      <Toggle label="Your memory and past chats" checked={channel.grants.memory} disabled={busy} onChange={memory => grant({ memory })} />
      <Toggle label="Files and commands on the Host" checked={channel.grants.computer} disabled={busy} onChange={computer => grant({ computer })} />
      <Text style={s.meta}>{t('Commands can read everything on the Host, including your other data.')}</Text>
      {accounts.map(account => <View key={account.id}><Toggle label={[account.name, account.account].filter(Boolean).join(' · ')} checked={granted.includes(account.id)} disabled={busy} onChange={on => grant({ connectors: on ? [...granted, account.id] : granted.filter(id => id !== account.id) })} />
        <Text style={s.meta}>{t(account.method === 'signin' ? 'With all its tools, including those that make changes' : 'Only to look things up')}</Text></View>)}
    </View>
    <Fold label="Recent messages"><Messages calls={calls} id={channel.id} /></Fold>
    {channel.status !== 'pending' && <TextAction label={channel.status === 'muted' ? 'Unmute' : 'Mute'} disabled={busy} onPress={() => { void update({ status: channel.status === 'muted' ? 'active' : 'muted' }) }} />}
    <Remove busy={busy} warning="This deletes the messages, instructions and files of this chat from Kami. A new message there starts it again." onRemove={() => { void change(() => calls.remove(channel.id)) }} />
  </Card>
}

function Messages({ calls, id }: { calls: Calls; id: string }) {
  const { t, language } = useLocale(), [messages, setMessages] = useState<ChannelMessage[]>()
  useEffect(() => { const call = new AbortController(); void calls.messages(id, call.signal).then(page => setMessages(page.messages ?? []), () => { if (!call.signal.aborted) setMessages([]) }); return () => call.abort() }, [calls, id])
  if (!messages) return <Hint>{t('Loading…')}</Hint>
  if (!messages.length) return <Hint>{t('No messages yet.')}</Hint>
  return <>{messages.map(message => <View key={message.seq}><Text style={s.caption}>{message.senderName} · {new Date(message.at).toLocaleString(language, { dateStyle: 'short', timeStyle: 'short' })}</Text><Text selectable style={[s.meta, { color: ink }]}>{message.text}</Text></View>)}</>
}
