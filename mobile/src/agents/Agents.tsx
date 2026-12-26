import { useEffect, useState } from 'react'
import { Alert, Pressable, StyleSheet, Text, View } from 'react-native'
import { ChevronRight, Plus } from 'lucide-react-native'
import { signInEnded } from '../../../frontend/src/agents/AgentsManager'
import { addStep, services, useBeginSignIn as useBegin, type SignInStep } from '../../../frontend/src/agents/signIn'
import { accountState, cliMakers, cliNames, resetTime, windowName } from '../../../frontend/src/agents/text'
import { useAccount, useAccounts, useAgents, useSignIn, useTasks } from '../../../frontend/src/agents/useAgents'
import type { AgentCLI, AgentCLIId, AgentLogin, AgentQuota } from '../../../frontend/src/api/agentCalls'
import { ApiError } from '../api'
import { Card, reason, Remove, useChange } from '../connections/shared'
import { Choice } from '../extensions/Choice'
import { Fact, TextAction, Toolbar, x } from '../extensions/shared'
import { useLocale } from '../locale'
import { accent, Button, danger, Field, Hint, ink, muted, Panel, s, SheetScroll, wash } from '../ui'
import { SignInSteps } from './SignInSteps'

/** What the bell or a return from the browser leads to. It is a new object each time. */
export type AgentsFocus = { account?: string; attempt?: string }

function useBeginSignIn(onStep: (step: SignInStep) => void) {
  const { t } = useLocale()
  return useBegin(onStep, failure => reason(failure, t('Could not start the sign-in. Try again.')))
}

/** The accounts of the coding agents. */
export function Agents({ focus }: { focus?: AgentsFocus }) {
  const { t } = useLocale(), manager = useAgents()!, { loaded, problem, clis, accounts } = useAccounts()
  const [open, setOpen] = useState<string>(), [step, setStep] = useState<SignInStep>()
  const begin = useBeginSignIn(setStep)
  useEffect(() => {
    if (focus?.account) setOpen(focus.account)
    setStep(focus?.attempt ? { step: 'attempt', id: focus.attempt } : undefined)
  }, [focus])
  if (step) return <SignInPage step={step} returned={step.step === 'attempt' && step.id === focus?.attempt} onStep={setStep} onClose={() => setStep(undefined)} />
  const groups = [...new Set([...clis.map(cli => cli.id), ...accounts.map(row => row.cli)])].filter(id => accounts.some(row => row.cli === id))
  const own = accounts.filter(row => row.source === 'signed-in')
  const keysReady = accounts.some(row => row.source === 'kami-settings' && row.ready)
  return <SheetScroll>
    <Hint>{t('For bigger work, Kami gives tasks to these coding agents. It tries their accounts in the order of their numbers.')}</Hint>
    {!!problem && <><Hint error>{t(problem === 'unavailable' ? 'This Host cannot run agents.' : 'Could not load the agents.')}</Hint><Button label={t('Retry')} onPress={() => void manager.refresh()} /></>}
    {!loaded && !problem && <Hint>{t('Loading agents…')}</Hint>}
    {loaded && !own.length && <Panel>
      <Text style={s.body}>{keysReady ? t('OpenCode is ready with your API key') : t('Kami needs at least one agent to do bigger work')}</Text>
      <CLIChoices busy={begin.busy} onChoose={cli => begin.choose(cli)} />
      <Hint error>{begin.error}</Hint>
    </Panel>}
    {groups.map(id => {
      const cli = clis.find(cli => cli.id === id)
      return <View key={id} style={styles.group}>
        <Text accessibilityRole="header" style={s.caption}>{cli?.name ?? cliNames[id] ?? id}</Text>
        {accounts.map((row, index) => row.cli === id && <Account key={row.id} id={row.id} cli={cli} place={index + 1} last={index === accounts.length - 1}
          open={open === row.id} onToggle={() => setOpen(open === row.id ? undefined : row.id)} onStep={setStep} />)}
      </View>
    })}
    {own.length > 0 && <Button primary label={t('Add account')} onPress={() => setStep(addStep(manager))}><Plus size={18} color="#fff" /></Button>}
  </SheetScroll>
}

function CLIChoices({ busy, onChoose }: { busy: boolean; onChoose: (cli: AgentCLIId) => void }) {
  const { t } = useLocale()
  return <View>{(Object.keys(cliNames) as AgentCLIId[]).map(cli => <Pressable key={cli} accessibilityRole="button" accessibilityState={{ disabled: busy }} disabled={busy} onPress={() => onChoose(cli)}
    style={({ pressed }) => [s.row, styles.choice, pressed && s.pressed, busy && s.disabled]}>
    <View style={x.identity}><Text style={x.title}>{cliNames[cli]}</Text><Text style={s.meta}>{t(cliMakers[cli])}</Text></View><ChevronRight size={16} color={muted} />
  </Pressable>)}</View>
}

function Account({ id, cli, place, last, open, onToggle, onStep }: { id: string; cli?: AgentCLI; place: number; last: boolean; open: boolean; onToggle: () => void; onStep: (step: SignInStep) => void }) {
  const { t, language } = useLocale(), manager = useAgents()!, account = useAccount(id), running = useTasks().rows.filter(row => row.accounts.includes(id)).length
  const { busy, error, change } = useChange(ignore), begin = useBeginSignIn(onStep)
  if (!account) return null
  const { account: { name, login, source }, signIn, quota } = account
  const signingIn = signIn && !signInEnded(signIn), own = source === 'signed-in'
  const text = [login?.plan || quota.plan, accountState(account, t, language), running > 0 && t('Tasks running: {count}', { count: running })].filter(Boolean).join(' · ')
  return <Card title={place + '. ' + name} text={text} open={open} onToggle={onToggle} below={<>
    {account.signedIn && <Quota quota={quota} name={name} paid={account.account.cli === 'opencode'} />}
    {signingIn ? <Button label={t('Continue sign-in')} onPress={() => onStep({ step: 'attempt', id: signIn.id })} />
      : !account.signedIn && own && <Button label={t('Sign in')} busy={begin.busy} onPress={() => begin.again(account)} />}
    <Hint error>{error || begin.error}</Hint>
  </>}>
    <Details id={id} cli={cli} busy={busy} change={change} onSignIn={own && account.signedIn && !signingIn ? () => begin.again(account) : undefined} />
    <View style={x.actions}>
      {place > 1 && <TextAction label="Move up" disabled={busy} onPress={() => { void change(() => manager.move(id, -1)) }} />}
      {!last && <TextAction label="Move down" disabled={busy} onPress={() => { void change(() => manager.move(id, 1)) }} />}
    </View>
  </Card>
}
function ignore() {}

function Quota({ quota, name, paid }: { quota: AgentQuota; name: string; paid: boolean }) {
  const { t, language } = useLocale()
  if (!quota.known || !quota.windows?.length) return <Text style={s.meta}>{t(paid ? 'Pay as you go' : 'Usage is not known yet')}</Text>
  return <>{quota.windows.map(window => {
    const label = windowName(window.name, t), used = Math.round(Math.min(100, Math.max(0, window.usedPercent)))
    const text = [t('{percent}% used', { percent: used }), window.resetsAt && t('resets {time}', { time: resetTime(window.resetsAt, language) })].filter(Boolean).join(' · ')
    return <View key={window.name} accessible accessibilityRole="progressbar" accessibilityLabel={name + ' · ' + label} accessibilityValue={{ min: 0, max: 100, now: used, text }} style={styles.quota}>
      <View style={styles.quotaText}><Text style={[s.meta, { color: ink }]}>{label}</Text><Text style={s.meta}>{text}</Text></View>
      <View style={styles.bar}><View style={[styles.used, { width: `${used}%` }, used >= 90 && { backgroundColor: danger }]} /></View>
    </View>
  })}</>
}

function Details({ id, cli, busy, change, onSignIn }: { id: string; cli?: AgentCLI; busy: boolean; change: (work: () => Promise<unknown>) => Promise<boolean>; onSignIn?: () => void }) {
  const { t } = useLocale(), manager = useAgents()!, account = useAccount(id)!
  const { name, note = '', enabled, source, login } = account.account, own = source === 'signed-in'
  const [text, setText] = useState({ name, note })
  useEffect(() => { setText({ name, note }) }, [name, note])
  // The Host asks the CLI only if its last answer is old. Without one the card says what is known.
  useEffect(() => { if (account.signedIn) void manager.refreshQuota(id).catch(() => {}) }, [manager, id, account.signedIn])
  const remove = (stop: boolean) => change(async () => {
    try { await manager.removeAccount(id, stop) }
    catch (error) {
      if (stop || !(error instanceof ApiError) || error.code !== 'account_in_use') throw error
      Alert.alert(t('Remove'), t('Tasks are working on this account. Removing it stops them.'), [
        { text: t('Cancel'), style: 'cancel' }, { text: t('Stop them and remove'), style: 'destructive', onPress: () => { void remove(true) } },
      ])
    }
  })
  return <>
    <Field label={t('Name')} value={text.name} editable={!busy} maxLength={60} onChangeText={name => setText({ ...text, name })} />
    <Field label={t('When to use it')} value={text.note} editable={!busy} maxLength={500} multiline autoCapitalize="sentences" onChangeText={note => setText({ ...text, note })} />
    <Hint>{t('Kami reads this when it chooses an agent.')}</Hint>
    {(text.name.trim() !== name || text.note.trim() !== note) && <Button primary label={t('Save')} busy={busy} disabled={!text.name.trim()} onPress={() => { void change(() => manager.editAccount(id, { name: text.name.trim(), note: text.note.trim() })) }} />}
    <View>
      {!!login?.name && <Fact label="Signed in as" value={login.name} />}
      <Fact label="Models" value={account.models.length ? account.models.map(model => model.name || model.id).join(', ') : t('Not known yet')} />
      <Fact label="Version" value={cli?.installing ? t('Installing {name}…', { name: cli.name }) : cli?.version || t('Not installed yet')} />
    </View>
    {!!account.quotaError && <Hint>{t('Usage could not be read:')} {account.quotaError}</Hint>}
    {!own && <Hint>{t('This account uses the API keys from Settings, under Models. Change them there.')}</Hint>}
    <View style={x.actions}>
      {onSignIn && <TextAction label="Sign in again" disabled={busy} onPress={onSignIn} />}
      <TextAction label={enabled ? 'Turn off' : 'Turn on'} disabled={busy} onPress={() => { void change(() => manager.editAccount(id, { enabled: !enabled })) }} />
      {own && <Remove busy={busy} warning="Kami signs out of this account and forgets it. The account itself stays as it is." onRemove={() => { void remove(false) }} />}
    </View>
  </>
}

function SignInPage({ step, returned, onStep, onClose }: { step: SignInStep; returned: boolean; onStep: (step: SignInStep) => void; onClose: () => void }) {
  const { t } = useLocale(), manager = useAgents()!
  const attempt = useSignIn(step.step === 'attempt' ? step.id : ''), account = useAccount(attempt?.accountId ?? (step.step === 'service' ? step.account ?? '' : ''))
  const begin = useBeginSignIn(onStep), [cancelling, setCancelling] = useState(false), [cancelError, setCancelError] = useState('')
  const open = attempt && !signInEnded(attempt)
  // Another device cancelled it, or its account was removed.
  const gone = step.step === 'attempt' && !attempt
  const again = async () => {
    if (account) begin.again(account)
    else if (attempt) begin.choose(attempt.cli)
  }
  async function cancel() {
    setCancelling(true); setCancelError('')
    try { await manager.cancelSignIn(attempt!.id); onClose() }
    catch { setCancelError(t('The sign-in could not be cancelled. Try again.')); setCancelling(false) }
  }
  const title = attempt ? t('Sign in to {name}', { name: cliNames[attempt.cli] ?? attempt.cli }) : step.step === 'service' ? t('Sign in to {name}', { name: cliNames.opencode }) : t('Add account')
  return <SheetScroll>
    <Toolbar title={title} onBack={onClose} />
    {account && <Text style={s.meta}>{account.account.name}</Text>}
    {step.step === 'choose' && <Panel><Text style={s.body}>{t('Which agent do you want to add?')}</Text><CLIChoices busy={begin.busy} onChoose={cli => begin.choose(cli)} /></Panel>}
    {step.step === 'service' && <ServiceForm busy={begin.busy} onSubmit={login => { if (account) begin.again(account, login); else begin.add('opencode', login) }} />}
    {attempt && <SignInSteps key={attempt.id} attempt={attempt} returned={returned} onAgain={again} />}
    {gone && <><Hint>{t('This sign-in has ended.')}</Hint><Button primary label={t('Start a new sign-in')} onPress={() => onStep({ step: 'choose' })} /></>}
    <Hint error>{begin.error || cancelError}</Hint>
    {open && <Hint>{t('You can close this. The sign-in goes on, and Add account returns to it.')}</Hint>}
    {open && <View style={x.actions}>
      <TextAction label="Cancel sign-in" destructive disabled={cancelling} onPress={() => void cancel()} />
      <TextAction label="Add another account" onPress={() => onStep({ step: 'choose' })} />
    </View>}
    {attempt && !open && <Button label={t('Done')} onPress={onClose} />}
  </SheetScroll>
}

function ServiceForm({ busy, onSubmit }: { busy: boolean; onSubmit: (login: AgentLogin) => void }) {
  const { t } = useLocale(), [service, setService] = useState('opencode'), [other, setOther] = useState(''), [apiKey, setKey] = useState('')
  const id = service || other.trim()
  return <View style={styles.group}>
    <Choice label="Provider" value={service} disabled={busy} onChange={setService} options={[...services.map(([value, label]) => ({ value: value as string, label: label as string })), { value: '', label: 'Another provider' }]} />
    {!service && <Field label={t('OpenCode’s name for it')} value={other} editable={!busy} autoCorrect={false} maxLength={100} placeholder="mistral" onChangeText={setOther} />}
    <Field label={t('API key')} value={apiKey} editable={!busy} secureTextEntry autoCorrect={false} maxLength={8192} onChangeText={setKey} />
    <Hint>{t('Leave it empty to sign in on the provider’s page.')}</Hint>
    <Button primary label={t('Continue')} busy={busy} disabled={!id} onPress={() => onSubmit({ service: id, ...(apiKey.trim() && { apiKey: apiKey.trim() }) })} />
  </View>
}

const styles = StyleSheet.create({
  group: { gap: 10 }, choice: { minHeight: 60 },
  quota: { gap: 5 }, quotaText: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'space-between', columnGap: 12 },
  bar: { height: 6, borderRadius: 3, backgroundColor: wash, overflow: 'hidden' }, used: { height: 6, borderRadius: 3, backgroundColor: accent },
})
