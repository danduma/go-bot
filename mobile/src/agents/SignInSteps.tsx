import { memo, useEffect, useRef, useState, type ComponentRef } from 'react'
import { ActivityIndicator, AppState, Linking, Platform, StyleSheet, Text, TextInput, View } from 'react-native'
import * as Clipboard from 'expo-clipboard'
import { Check, ClipboardPaste, Copy, ExternalLink, UserRoundKey } from 'lucide-react-native'
import { signInEnded } from '../../../frontend/src/agents/AgentsManager'
import { signInWords } from '../../../frontend/src/agents/signIn'
import { cliNames } from '../../../frontend/src/agents/text'
import { useAccount, useAgents, useSignIn } from '../../../frontend/src/agents/useAgents'
import type { AgentSignIn } from '../../../frontend/src/api/agentCalls'
import { authorizationURL } from '../../../frontend/src/extensions/useAuthorization'
import { useStable } from '../../../frontend/src/useStable'
import { CardFrame } from '../cards/CardView'
import { reason } from '../connections/shared'
import { useLocale } from '../locale'
import { accent, Button, Hint, ink, quiet, s, success } from '../ui'
import { signInNote } from './signInNote'

/** What is left to do for one sign-in. The Host carries it on while nothing shows it.
 *  `returned` tells that the person comes back from the browser to an app that was closed. */
export function SignInSteps({ attempt, onAgain, returned = false }: { attempt: AgentSignIn; onAgain?: () => Promise<unknown>; returned?: boolean }) {
  const { t } = useLocale(), manager = useAgents()!, other = useAccount(attempt.sameAs ?? '')
  const [code, setCode] = useState(''), [copied, setCopied] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const alive = useRef(true), away = useRef(returned), field = useRef<ComponentRef<typeof TextInput>>(null)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  useEffect(() => { setError(''); setCopied(false) }, [attempt.id, attempt.state])
  const ended = signInEnded(attempt)
  useEffect(() => { if (ended) signInNote.forget(attempt.id) }, [attempt.id, ended])
  // Whoever leaves this page in the app is not brought back to it. While the browser is open, Android may also
  // take the page away on its own, and then the person still comes back.
  useEffect(() => () => { if (AppState.currentState === 'active') signInNote.forget(attempt.id) }, [attempt.id])

  const url = authorizationURL(attempt.url), { waits, failed } = signInWords(attempt, url, other?.account.name, t)
  const open = attempt.state === 'waiting' && !!url, asks = open && attempt.needsCode
  const back = useStable(() => {
    if (!away.current || !asks || AppState.currentState !== 'active') return
    away.current = false
    // The window takes a moment to get the keyboard again. The field may still count as focused.
    setTimeout(() => { field.current?.blur(); field.current?.focus() }, 300)
  })
  useEffect(() => {
    back()
    const listener = AppState.addEventListener('change', back)
    return () => listener.remove()
  }, [back, asks])

  async function run(work: () => Promise<unknown>) {
    setBusy(true); setError('')
    try { await work() }
    catch (failure) { if (alive.current) setError(reason(failure, t('Could not continue the sign-in. Try again.'))) }
    finally { if (alive.current) setBusy(false) }
  }
  async function browse() {
    setError('')
    away.current = true; signInNote.keep(attempt.id)
    try { await Linking.openURL(url!) }
    catch { away.current = false; signInNote.forget(attempt.id); if (alive.current) setError(t('Could not open the authorization page.')) }
  }
  async function copy() {
    try { await Clipboard.setStringAsync(attempt.userCode!); if (alive.current) { setCopied(true); setError('') } }
    catch { if (alive.current) setError(t('Copy failed. Try again.')) }
  }
  async function paste() {
    const text = (await Clipboard.getStringAsync().catch(() => '')).trim()
    if (!alive.current) return
    if (text) setCode(text)
    else field.current?.focus()
  }
  const send = () => run(async () => { await manager.giveCode(attempt.id, code.trim()); if (alive.current) setCode('') })
  return <View style={styles.steps}>
    {open && <>
      {!!attempt.userCode && <View style={styles.steps}>
        <Text style={s.body}>{t('Copy this code. The page asks for it.')}</Text>
        <Text selectable accessibilityLabel={attempt.userCode.split('').join(' ')} style={styles.code}>{attempt.userCode}</Text>
        <Button label={t(copied ? 'Copied' : 'Copy code')} onPress={() => void copy()}>{copied ? <Check size={18} color={ink} /> : <Copy size={18} color={ink} />}</Button>
      </View>}
      <Button primary={!asks || !code.trim()} label={t('Open sign-in page')} onPress={() => void browse()}><ExternalLink size={18} color={!asks || !code.trim() ? '#fff' : ink} /></Button>
      {asks && <>
        <View style={s.fieldWrap}><Text style={s.caption}>{t('Code or address from that page')}</Text>
          <TextInput ref={field} accessibilityLabel={t('Code or address from that page')} placeholderTextColor={quiet} style={s.field} value={code} editable={!busy} maxLength={16384}
            autoCapitalize="none" autoCorrect={false} spellCheck={false} autoComplete="one-time-code" returnKeyType="go" onChangeText={setCode} onSubmitEditing={() => { if (code.trim() && !busy) void send() }} />
        </View>
        {!code && <Button label={t('Paste')} disabled={busy} onPress={() => void paste()}><ClipboardPaste size={18} color={ink} /></Button>}
        {(!!code.trim() || busy) && <Button primary label={t('Continue')} busy={busy} onPress={() => void send()} />}
      </>}
    </>}
    {!!waits && <View accessible accessibilityLiveRegion="polite" style={s.row}><ActivityIndicator color={accent} /><Text style={[s.meta, styles.fill]}>{waits}</Text></View>}
    {attempt.state === 'done' && <View accessible accessibilityLiveRegion="polite" style={s.row}><Check size={19} color={success} /><Text style={s.body}>{t('Signed in.')}</Text></View>}
    {!!failed && <>
      <Hint error>{failed}</Hint>
      {onAgain ? <Button primary label={t('Start a new sign-in')} busy={busy} onPress={() => void run(onAgain)} /> : <Hint>{t('Start it again in Settings, under Agents.')}</Hint>}
    </>}
    <Hint error>{error}</Hint>
  </View>
}

/** A sign-in that Kami began in the chat. */
export const SignInCard = memo(function SignInCard({ account: id }: { account: string }) {
  const { t } = useLocale(), manager = useAgents(), account = useAccount(id), attempt = useSignIn(account?.signIn?.id ?? '')
  if (!account || !attempt) return null
  return <CardFrame icon={UserRoundKey} title={t('Sign in to {name}', { name: cliNames[account.account.cli] ?? account.account.cli })} note={account.account.name}>
    {/* The Host does not say which provider OpenCode was signing in to, and Settings asks. */}
    <SignInSteps attempt={attempt} onAgain={account.account.cli === 'opencode' ? undefined : () => manager!.signInAgain(id)} />
  </CardFrame>
})

const styles = StyleSheet.create({
  steps: { gap: 12 }, fill: { flex: 1 },
  code: { color: ink, fontSize: 26, lineHeight: 36, letterSpacing: 2, textAlign: 'center', fontFamily: Platform.OS === 'ios' ? 'Menlo' : 'monospace' },
})
