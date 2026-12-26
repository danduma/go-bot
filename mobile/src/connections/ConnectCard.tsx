import { useEffect, useState } from 'react'
import { Linking, Switch, Text, View } from 'react-native'
import { Check, Plug } from 'lucide-react-native'
import type { ConnectCard as Card } from '../../../frontend/src/chat/cards/card'
import type { ConnectionField } from '../../../frontend/src/api/connectionCalls'
import { googleSetup, setupInput, signInAddress } from '../../../frontend/src/connections/connectChat'
import { connectText } from '../../../frontend/src/connections/text'
import { connectSetupError } from '../../../frontend/src/connections/setupErrors'
import { connectSetupText, setupNotes } from '../../../frontend/src/connections/setupText'
import { useConnectFlow } from '../../../frontend/src/connections/useConnectFlow'
import { useConnectAuthorization } from '../../../frontend/src/connections/useConnectAuthorization'
import { AuthorizationProgress, MCPDetails } from '../extensions/Authorizations'
import { CardFrame } from '../cards/CardView'
import { useLocale } from '../locale'
import { Button, Field, Hint, s, Sheet } from '../ui'

export function ConnectCard({ callId, card }: { callId: string; card: Card }) {
  const { t, language } = useLocale()
  const { flow, busy, failed, load, start, check } = useConnectFlow(callId)
  const auth = useConnectAuthorization(flow, load)
  const [values, setValues] = useState<Record<string, string>>({}), [signingIn, setSigningIn] = useState(false), [linkFailed, setLinkFailed] = useState(false)
  useEffect(() => setValues({}), [flow?.step, flow?.status])
  useEffect(() => { if (flow?.status !== 'signin') setSigningIn(false) }, [flow?.status])
  const st = (key: string) => connectSetupText(language, key)
  const ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const guide = card.service === 'google' && flow?.status === 'setup' && flow.step ? googleSetup[flow.step] : undefined
  const url = signInAddress(flow?.url), complete = flow?.status === 'completed'
  const status = complete ? ct('Your task has continued.') : flow?.status === 'resuming' ? ct('Continuing your task…')
    : flow?.status === 'signin' ? t('Sign-in needed') : flow?.status === 'connecting' ? t('Connecting…') : undefined
  const input = setupInput(flow, values)
  // Offered before the guided steps, for someone who already has a client.
  const existing = flow?.step === 'project' ? flow.fields?.find(field => field.id === 'desktopJSON') : undefined
  const open = async (address: string) => {
    setLinkFailed(false)
    try { await Linking.openURL(address) } catch { setLinkFailed(true) }
  }
  const field = (field: ConnectionField) => field.id === 'confirmation'
    ? <View key={field.id} style={{ gap: 6 }}><Text style={s.body}>{st(field.label)}</Text><Switch accessibilityLabel={st(field.label)} disabled={busy} value={values[field.id] === 'true'} onValueChange={value => setValues(before => ({ ...before, [field.id]: String(value) }))} /></View>
    : <Field key={field.id} label={st(t(field.label))} placeholder={field.placeholder} secureTextEntry={field.secret && field.id !== 'desktopJSON'} multiline={field.id === 'desktopJSON'} autoCorrect={false} autoCapitalize="none" maxLength={8192}
      editable={!busy} value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChangeText={value => setValues(before => ({ ...before, [field.id]: value }))} />
  return <CardFrame icon={complete ? Check : Plug} title={card.text} note={[status, flow?.account].filter(Boolean).join(' · ')}>
    {!!card.reason && !complete && <Text style={s.body}>{card.reason}</Text>}
    <Text style={s.body}>{ct('New connections can only read. You can allow changes in Settings.')}</Text>
    {!complete && <Text style={s.meta}>{ct('Your task will continue after sign-in, even if you close Kami.')}</Text>}
    <Hint error>{(flow?.error ? connectSetupError(language, flow.error) : undefined) || ((failed && !flow?.error) || linkFailed || auth.failed ? t('Could not load connections.') : undefined)}</Hint>
    <Hint error>{auth.authorization.error || auth.mcp.error ? t(auth.authorization.error || auth.mcp.error) : undefined}</Hint>
    {flow?.status === 'setup' && flow.step && <View style={{ gap: 10 }}>
      {existing && <><Text style={s.body}>{st(setupNotes.existing)}</Text>{field(existing)}</>}
      {guide && <><Text accessibilityRole="header" style={s.body}>{ct(guide.title)}</Text><Text style={s.body}>{ct(guide.text)}</Text><Button label={t('Open the setup page')} onPress={() => void open(guide.url)} /></>}
      {guide && flow.step && <Text style={s.body}>{st(setupNotes[flow.step])}</Text>}
      {!!flow.redirect && <Text selectable style={s.meta}>{t('Redirect address')}: {flow.redirect}</Text>}
      {flow.fields?.filter(item => item !== existing).map(field)}
      <Button primary label={ct('Check this step')} busy={busy} disabled={input.missing} onPress={() => { void check(flow.step!, input.values).then(saved => { if (saved) setValues({}) }) }} />
    </View>}
    {flow?.status === 'signin' && flow.connectionId && <Button primary label={t('Sign in')} busy={busy || auth.opening} onPress={() => void auth.signIn()} />}
    {url && flow?.status === 'signin' && !flow.connectionId && <Button primary label={t('Sign in')} onPress={() => setSigningIn(true)} />}
    {(!flow || flow.status === 'failed' || flow.status === 'setup' && !flow.step || flow.status === 'signin' && !flow.connectionId && !url) && <Button primary label={t(flow?.status === 'signin' ? 'Sign in' : 'Connect')} busy={busy} onPress={() => void start()} />}
    {!complete && <Button label={t('Refresh')} disabled={busy} onPress={() => void load()} />}
    {auth.authorization.attempt && <Sheet title={t('Sign in')} onClose={auth.authorization.close}><AuthorizationProgress state={auth.authorization} connection /></Sheet>}
    {auth.mcp.attempt && auth.mcp.selected && <Sheet title={t('Sign in')} onClose={auth.mcp.close}><MCPDetails state={auth.mcp} /></Sheet>}
    {signingIn && url && <Sheet title={t('Sign in')} onClose={() => { setSigningIn(false); void load() }}>
      <View style={{ gap: 12 }}><Text style={s.body}>{ct('New connections can only read. You can allow changes in Settings.')}</Text>
        <Button primary label={t('Continue in browser')} onPress={() => void open(url)} />
        <Hint error>{linkFailed ? t('Could not load connections.') : undefined}</Hint>
        <Button label={t('Refresh')} onPress={() => void load()} />
      </View>
    </Sheet>}
  </CardFrame>
}
