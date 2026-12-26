import { useEffect, useState } from 'react'
import { Linking, Pressable, StyleSheet, Switch, Text, View } from 'react-native'
import { CalendarDays, Check, Folder, Mail, Plug } from 'lucide-react-native'
import type { ConnectCard as Card } from '../../../frontend/src/chat/cards/card'
import type { ConnectionField } from '../../../frontend/src/api/connectionCalls'
import { clientFile, googleSetup, setupInput, setupPath, signInAddress, type ConnectFlow } from '../../../frontend/src/connections/connectChat'
import { connectText } from '../../../frontend/src/connections/text'
import { permissionText, type PermissionText } from '../../../frontend/src/connections/permissionText'
import { connectView, explanation, permissionHints } from '../../../frontend/src/connections/permissions'
import { connectSetupError } from '../../../frontend/src/connections/setupErrors'
import { connectSetupText, setupNotes } from '../../../frontend/src/connections/setupText'
import { useConnectFlow } from '../../../frontend/src/connections/useConnectFlow'
import { useConnectAuthorization } from '../../../frontend/src/connections/useConnectAuthorization'
import { AuthorizationProgress, MCPDetails } from '../extensions/Authorizations'
import { JSONFile } from '../extensions/JSONFile'
import { CardFrame } from '../cards/CardView'
import { useLocale } from '../locale'
import { accent, Button, Field, Hint, ink, muted, s, Sheet, SheetScroll } from '../ui'

const icons = { mail: Mail, calendar: CalendarDays, files: Folder } as const

export function ConnectCard({ callId, card }: { callId: string; card: Card }) {
  const { t, language } = useLocale()
  const { flow, busy, failed, unread, load, start, check } = useConnectFlow(callId)
  const auth = useConnectAuthorization(flow, load)
  const [touched, setTouched] = useState<Record<string, boolean>>({}), [explaining, setExplaining] = useState(false), [signingIn, setSigningIn] = useState(false), [linkFailed, setLinkFailed] = useState(false)
  useEffect(() => { if (flow?.status !== 'signin') setSigningIn(false) }, [flow?.status])
  const pt = (key: PermissionText, values?: Record<string, string>) => permissionText(language, key, values)
  const ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const view = connectView(card, flow, touched)
  const url = signInAddress(flow?.url), done = flow?.status === 'completed' || flow?.status === 'resuming'
  const signing = flow?.status === 'signin' || flow?.status === 'connecting'
  const problem = flow?.error ? connectSetupError(language, flow.error) : undefined
  // Nothing on the card is certain while the Host does not answer.
  const unreachable = unread || (failed || auth.failed) && !problem
  const open = async (address: string) => {
    setLinkFailed(false)
    try { await Linking.openURL(address) } catch { setLinkFailed(true) }
  }

  // One tap goes on to the sign-in, when the account needs no setup first.
  async function go() {
    const next = await start(view?.send)
    if (next?.status !== 'signin') return
    if (next.connectionId) await auth.signIn(next)
    else if (signInAddress(next.url)) setSigningIn(true)
  }
  const Icon = view ? card.permissions?.length === 1 ? icons[card.permissions[0] as keyof typeof icons] ?? Mail : Mail : Plug
  if (done) return <CardFrame icon={Check} title={view ? view.connected.map(name => t(name)).join(', ') || view.account : card.text} note={[flow.account, pt('Connected')].filter(Boolean).join(' · ')}>
    {!!view?.refused.length && <Text style={s.meta}>{pt('{name} was not allowed.', { name: view.refused.map(name => t(name)).join(', ') })}</Text>}
  </CardFrame>

  const title = view ? pt(view.changes ? 'Allow changes in {name}' : 'Connect {name}', { name: t(view.title) }) : card.text
  const promise = !view ? ct('New connections can only read. You can allow changes in Settings.') : flow?.access === 'write' ? pt('Kami may make changes here without asking, as you chose in Settings.')
    : pt(view.changes ? 'Kami can then organize things here, such as archive or label. It never sends or permanently deletes anything without your approval.' : 'Kami can read what you tick. It never sends or permanently deletes anything without your approval.')
  const setup = flow?.status === 'setup' && flow.step
  const label = view ? pt('Continue with {service}', { service: view.account }) : t(signing ? 'Sign in' : 'Connect')
  return <CardFrame icon={Icon} title={title}>
    <View>
      <Text style={styles.promise}>{promise}</Text>
      {view && <Pressable accessibilityRole="button" onPress={() => setExplaining(true)} style={({ pressed }) => [styles.more, pressed && s.pressed]}><Text style={styles.moreText}>{pt('Find out more')}</Text></Pressable>}
    </View>
    {!setup && view && !view.changes && <View accessibilityLabel={pt('What Kami may use')}>
      {view.rows.map((row, index) => <Pressable key={row.id} accessibilityRole="checkbox" accessibilityLabel={t(row.name)} accessibilityState={{ checked: row.ticked, disabled: row.fixed || busy }} disabled={row.fixed || busy}
        onPress={() => setTouched(before => ({ ...before, [row.id]: !row.ticked }))} style={({ pressed }) => [styles.row, index > 0 && styles.nextRow, pressed && s.pressed]}>
        <View style={[styles.box, row.ticked && styles.ticked, row.allowed && s.disabled]}>{row.ticked && <Check size={15} strokeWidth={3} color="#fff" />}</View>
        <View style={styles.fill}><Text style={styles.name}>{t(row.name)}</Text><Text style={s.meta}>{pt(row.allowed ? 'Connected' : permissionHints[row.id])}</Text></View>
      </Pressable>)}
    </View>}
    {signing && !problem && !unreachable && <Text style={s.meta}>{(view ? pt('Finish signing in with {service} to go on.', { service: view.account }) : t(flow?.status === 'connecting' ? 'Connecting…' : 'Sign-in needed')) + ' ' + ct('Your task will continue after sign-in, even if you close Kami.')}</Text>}
    <Hint error>{unread ? undefined : problem}</Hint>
    {linkFailed && <Hint error>{t('Could not open the authorization page.')}</Hint>}
    {unreachable && <Hint error>{unread ? pt('Could not reach Kami.') : t('Could not continue the sign-in. Try again.')}</Hint>}
    {/* A failed check keeps the form, with everything typed into it. */}
    {setup ? <Setup key={setup} card={card} flow={flow} busy={busy} open={open} check={async values => {
        const next = await check(setup, values)
        if (next?.status === 'signin' && next.connectionId) await auth.signIn(next)
        return !!next
      }} />
      : unreachable ? <Button primary label={pt('Try again')} disabled={busy || auth.opening} onPress={() => void (unread || !flow ? load() : go())} />
      : <Button primary label={label} busy={busy || auth.opening} disabled={!flow || view && !view.ready} onPress={() => { if (signing && url && !flow?.connectionId) setSigningIn(true); else void go() }} />}
    {explaining && view && <Sheet title={pt('What Kami can do with your {service} account', { service: view.account })} onClose={() => setExplaining(false)}><SheetScroll>
      {explanation.map(([heading, text]) => <View key={heading} style={{ gap: 2 }}><Text accessibilityRole="header" style={styles.name}>{pt(heading)}</Text><Text style={styles.promise}>{pt(text, { service: view.account })}</Text></View>)}
    </SheetScroll></Sheet>}
    {auth.authorization.attempt && <Sheet title={t('Sign in')} onClose={auth.authorization.close}><AuthorizationProgress state={auth.authorization} connection /></Sheet>}
    {auth.mcp.attempt && auth.mcp.selected && <Sheet title={t('Sign in')} onClose={auth.mcp.close}><MCPDetails state={auth.mcp} /></Sheet>}
    {signingIn && url && <Sheet title={t('Sign in')} onClose={() => { setSigningIn(false); void load() }}>
      <View style={{ gap: 12 }}><Text style={s.body}>{promise}</Text>
        <Button primary label={t('Continue in browser')} onPress={() => void open(url)} />
      </View>
    </Sheet>}
  </CardFrame>
}

/** The steps for an account that needs the owner's own application. */
function Setup({ card, flow, busy, open, check }: { card: Card; flow: ConnectFlow; busy: boolean; open: (address: string) => Promise<void>; check: (values: Record<string, string>) => Promise<boolean> }) {
  const { t, language } = useLocale(), [values, setValues] = useState<Record<string, string>>({})
  const st = (key: string) => connectSetupText(language, key), ct = (key: Parameters<typeof connectText>[1]) => connectText(language, key)
  const step = flow.step!, guide = card.service === 'google' ? googleSetup[step] : undefined, input = setupInput(flow, values)
  const [path, setPath] = useState(() => setupPath(flow))
  const file = path === 'have' || !path && flow.fields?.some(field => field.id === clientFile)
  const change = (id: string, value: string) => setValues(before => ({ ...before, [id]: value }))
  const field = (field: ConnectionField) => field.id === 'confirmation'
    ? <View key={field.id} style={{ gap: 6 }}><Text style={s.body}>{st(field.label)}</Text><Switch accessibilityLabel={st(field.label)} disabled={busy} value={values[field.id] === 'true'} onValueChange={value => change(field.id, String(value))} /></View>
    : <Field key={field.id} label={st(t(field.label))} placeholder={field.placeholder} secureTextEntry={field.secret} autoCorrect={false} autoCapitalize="none" maxLength={8192}
      editable={!busy} value={values[field.id] ?? (field.secret ? '' : field.default ?? '')} onChangeText={value => change(field.id, value)} />
  return <View style={{ gap: 10 }}>
    {path && <View accessibilityRole="tablist" style={styles.paths}>{([['have', 'Have credentials'], ['create', 'Create new']] as const).map(([id, label]) => <Pressable key={id} accessibilityRole="tab" accessibilityState={{ selected: path === id, disabled: busy }} disabled={busy}
      onPress={() => setPath(id)} style={[styles.path, path === id && styles.pathOn]}><Text numberOfLines={1} style={[s.caption, path === id && { color: ink, fontWeight: '600' }]}>{st(label)}</Text></Pressable>)}</View>}
    {path === 'have' ? <Text style={s.body}>{st(setupNotes.existing)}</Text>
      : guide && <><Text accessibilityRole="header" style={styles.name}>{ct(guide.title)}</Text><Text style={s.body}>{ct(guide.text)}</Text><Button label={t('Open the setup page')} onPress={() => void open(guide.url)} /><Text style={s.body}>{st(setupNotes[step])}</Text></>}
    {!!flow.redirect && path !== 'have' && <Text selectable style={s.meta}>{t('Redirect address')}: {flow.redirect}</Text>}
    {file ? <JSONFile busy={busy} onChoose={json => void check({ [clientFile]: json })} />
      : <>{input.fields.map(field)}<Button primary label={ct('Check this step')} busy={busy} disabled={input.missing} onPress={() => { void check(values).then(saved => { if (saved) setValues({}) }) }} /></>}
  </View>
}

const styles = StyleSheet.create({
  paths: { flexDirection: 'row', padding: 3, borderRadius: 24, backgroundColor: '#f3f4f5' },
  path: { flex: 1, minHeight: 40, alignItems: 'center', justifyContent: 'center', paddingHorizontal: 8, borderRadius: 21 },
  pathOn: { backgroundColor: '#fff', boxShadow: '0 2px 9px rgba(23,25,28,0.07)' },
  promise: { color: muted, fontSize: 15, lineHeight: 21 },
  more: { minHeight: 40, justifyContent: 'center', alignSelf: 'flex-start' },
  moreText: { color: ink, fontSize: 14, fontWeight: '600', textDecorationLine: 'underline' },
  row: { minHeight: 56, flexDirection: 'row', alignItems: 'center', gap: 14, paddingVertical: 8 },
  nextRow: { borderTopWidth: StyleSheet.hairlineWidth, borderColor: muted },
  box: { width: 22, height: 22, borderRadius: 6, borderWidth: 1.5, borderColor: muted, alignItems: 'center', justifyContent: 'center' },
  ticked: { backgroundColor: accent, borderColor: accent },
  fill: { flex: 1, minWidth: 0 },
  name: { color: ink, fontSize: 15, lineHeight: 21, fontWeight: '600' },
})
