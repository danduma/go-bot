import { memo, useEffect, useRef, useState } from 'react'
import { Pressable, StyleSheet, Text, View } from 'react-native'
import { ChevronDown, Square } from 'lucide-react-native'
import { taskActive } from '../../../frontend/src/agents/AgentsManager'
import { taskLog } from '../../../frontend/src/agents/taskLog'
import { elapsed, taskFailure, taskPose, taskState, workerText } from '../../../frontend/src/agents/text'
import { useAgents, useNow, useTask, useTaskDetail, useTeam } from '../../../frontend/src/agents/useAgents'
import type { AgentTask, AgentTaskDetail } from '../../../frontend/src/api/agentCalls'
import type { Character } from '../../../frontend/src/bots/bits'
import { Bit, useChief } from '../Bit'
import { CardFrame } from '../cards/CardView'
import { reason } from '../connections/shared'
import { x } from '../extensions/shared'
import { useLocale } from '../locale'
import { MarkdownText } from '../MarkdownText'
import { Button, edge, Hint, ink, muted, s } from '../ui'

/** What a task does now and for how long it has been at it. */
export function TaskStatus({ task }: { task: AgentTask }) {
  const { t } = useLocale(), active = taskActive(task), now = useNow(active)
  return <Text style={s.meta}>{taskState(task, t)}{active && task.since ? ' · ' + elapsed(now - Date.parse(task.since)) : ''}</Text>
}

/** One task of the coding agents and its helpers. The owner tells Kami what should change. */
export const TaskCard = memo(function TaskCard({ id }: { id: string }) {
  const { t, language } = useLocale(), manager = useAgents(), task = useTask(id), looks = useTeam(task)
  const [open, setOpen] = useState(false), [stopping, setStopping] = useState(false), [error, setError] = useState('')
  const alive = useRef(true)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  if (!task) return null
  const active = taskActive(task), failure = taskFailure(task, t, language)
  async function stop() {
    setStopping(true); setError('')
    try { await manager!.stopTask(id) }
    catch (failure) { if (alive.current) setError(reason(failure, t('The task could not be stopped. Try again.'))) }
    finally { if (alive.current) setStopping(false) }
  }
  return <CardFrame request={id} icon={<Bit look={looks[0]} state={taskPose[task.state]} size={38} still={!active} />} title={t(task.task.job)} note={task.task.description}>
    <View style={styles.now}>
      <TaskStatus task={task} />
      {active && !!task.step && <Text style={styles.step}>{task.step}</Text>}
      {task.questions?.map(question => <Text key={question.id} style={s.body}>{question.title}</Text>)}
      {!!failure && <Text selectable style={s.body}>{failure}</Text>}
    </View>
    {!!task.helpers?.length && <View accessibilityLabel={t('Helpers')} style={styles.helpers}>
      {task.helpers.map((helper, index) => <Helper key={helper.task.id} task={helper} look={looks[index + 1]} />)}
    </View>}
    {task.agent && <Text style={styles.small}>{workerText(task.agent)}</Text>}
    <Hint error>{error}</Hint>
    {open && <TaskLog id={id} />}
    <View style={styles.actions}>
      <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} onPress={() => setOpen(!open)} style={({ pressed }) => [s.row, styles.more, pressed && s.pressed]}>
        <Text style={x.actionText}>{t(open ? 'Hide the work' : task.state === 'completed' ? 'Show the result' : 'Show the work')}</Text><ChevronDown size={15} color={muted} style={open ? styles.turned : undefined} />
      </Pressable>
      {active && <Button label={t(stopping ? 'Stopping…' : 'Stop')} disabled={stopping} onPress={() => void stop()}><Square size={12} color={ink} /></Button>}
    </View>
  </CardFrame>
})

function Helper({ task, look }: { task: AgentTask; look: Character }) {
  const { t } = useLocale(), active = taskActive(task)
  return <View style={[s.row, styles.helper]}>
    <Bit look={look} state={taskPose[task.state]} size={30} still={!active} />
    <View style={styles.fill}><Text style={x.title}>{t(task.task.job)}</Text><TaskStatus task={task} />
      {active && !!task.step && <Text style={styles.step}>{task.step}</Text>}
      {task.agent && <Text style={styles.small}>{workerText(task.agent)}</Text>}</View>
  </View>
}

function TaskLog({ id }: { id: string }) {
  const { t } = useLocale(), { called } = useChief(), detail = useTaskDetail(id)
  if (!detail) return <Hint>{t('Loading…')}</Hint>
  const result = detail.result?.content.flatMap(part => part.text ?? []).join('\n\n')
  const log = taskLog(detail.messages ?? [], result)
  return <View style={styles.log}>
    {!!result && <View style={styles.part}><Heading text={t('Result')} /><MarkdownText text={result} /></View>}
    {!!detail.talk?.length && <Talk talk={detail.talk} />}
    {log.length > 0 && <View style={styles.part}><Heading text={t('Log')} />{log.map(({ by, text }, index) => by === 'tool' ? <Text key={index} selectable numberOfLines={4} style={styles.did}>{text}</Text>
      : <View key={index}>{by === 'kami' && <Text style={styles.small}>{called}</Text>}<MarkdownText text={text} /></View>)}</View>}
    {!!detail.changed?.length && <View style={styles.part}><Heading text={t('Changed files')} />{detail.changed.map(file => <Text key={file} selectable style={s.meta}>{file}</Text>)}</View>}
    <Hint error>{detail.changedError}</Hint>
    {!result && !detail.talk?.length && !log.length && <Hint>{t('Nothing to show yet.')}</Hint>}
  </View>
}

function Talk({ talk }: { talk: NonNullable<AgentTaskDetail['talk']> }) {
  const { t, language } = useLocale()
  return <View style={styles.part}><Heading text={t('Messages between agents')} />{talk.map((item, index) => <View key={index}>
    <Text style={styles.small}>{[t('{from} to {to}', { from: t(item.fromName), to: t(item.toName) }), new Date(item.at).toLocaleTimeString(language, { hour: 'numeric', minute: '2-digit' }), item.state === 'failed' && t('Not delivered')].filter(Boolean).join(' · ')}</Text>
    <Text selectable style={s.body}>{item.text}</Text>
  </View>)}</View>
}
function Heading({ text }: { text: string }) { return <Text accessibilityRole="header" style={s.caption}>{text}</Text> }

const styles = StyleSheet.create({
  fill: { flex: 1 }, now: { gap: 3 }, step: { color: ink, fontSize: 14, lineHeight: 20 }, small: { color: muted, fontSize: 12, lineHeight: 17 },
  helpers: { gap: 10 }, helper: { alignItems: 'flex-start' },
  actions: { flexDirection: 'row', flexWrap: 'wrap', alignItems: 'center', justifyContent: 'space-between', gap: 8 }, more: { minHeight: 44, gap: 5 }, turned: { transform: [{ rotate: '180deg' }] },
  log: { gap: 16, paddingTop: 12, borderTopWidth: StyleSheet.hairlineWidth, borderColor: edge }, part: { gap: 8 },
  did: { color: muted, fontSize: 12, lineHeight: 18, fontFamily: 'monospace' },
})
