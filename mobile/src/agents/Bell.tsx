import { createContext, useContext, useEffect, useState, useSyncExternalStore } from 'react'
import { Pressable, StyleSheet, Text, View } from 'react-native'
import { Bell as BellIcon, CircleHelp, KeyRound, ShieldAlert } from 'lucide-react-native'
import { useTask, useTasks, useTeam } from '../../../frontend/src/agents/useAgents'
import { taskPose } from '../../../frontend/src/agents/text'
import type { WaitingItem, WaitingList } from '../../../frontend/src/agents/waiting'
import { usePlaces } from '../../../frontend/src/apps/placesContext'
import type { Controller } from '../api'
import { Bit, useChief } from '../Bit'
import { x } from '../extensions/shared'
import { useLocale } from '../locale'
import { accent, Button, Hint, IconButton, ink, muted, s, Sheet, SheetScroll } from '../ui'
import { TaskStatus } from './TaskCard'

type Waiting = { api: Controller; list: WaitingList; onOpen: (item: WaitingItem) => void; onTask: (chat: string, task: string) => void; onChat: (chat: string) => void }
/** What the bell of every screen shows, and where it leads. */
export const BellContext = createContext<Waiting | undefined>(undefined)

/** What waits for the owner, and the tasks at work, in the header of every screen. A phone has room for one button. */
export function Bell({ color = ink, background }: { color?: string; background?: string }) {
  const waiting = useContext(BellContext)!
  const { t } = useLocale(), { items } = useSyncExternalStore(waiting.list.subscribe, waiting.list.get), running = useTasks().rows.filter(row => row.active).length
  const [open, setOpen] = useState(false)
  const label = [items.length ? t('Waiting for you: {count}', { count: items.length }) : t('Waiting for you'), running > 0 && t('Tasks running: {count}', { count: running })].filter(Boolean).join(', ')
  return <>
    <View><IconButton label={label} accessibilityState={{ expanded: open }} style={{ backgroundColor: background }} onPress={() => setOpen(true)}><BellIcon size={21} color={color} strokeWidth={1.75} /></IconButton>
      {items.length > 0 && <Count value={items.length} />}{running > 0 && <Count value={running} work />}</View>
    {open && <BellSheet {...waiting} running={running} onClose={() => setOpen(false)} />}
  </>
}
/** Requests are counted above the bell, and tasks at work below it. */
function Count({ value, work }: { value: number; work?: boolean }) {
  return <View pointerEvents="none" importantForAccessibility="no-hide-descendants" accessibilityElementsHidden style={[styles.count, work && styles.work]}>
    <Text maxFontSizeMultiplier={1} style={[styles.number, work && { color: ink }]}>{value > 99 ? '99+' : value}</Text></View>
}

const icons = { approval: ShieldAlert, question: CircleHelp, 'sign-in': KeyRound }
const kinds = { approval: 'Approval needed', question: 'Answer needed', 'sign-in': 'Sign-in needed' } as const

function BellSheet({ api, list, onOpen, onTask, running, onClose }: Waiting & { running: number; onClose: () => void }) {
  const { t } = useLocale(), { items, error } = useSyncExternalStore(list.subscribe, list.get), { rows } = useTasks()
  const { called } = useChief(), places = usePlaces(), [titles, setTitles] = useState<ReadonlyMap<string, string>>(new Map())
  // Only the names of chats come from here, so the list shows without them.
  useEffect(() => {
    let shown = true
    api.sessions().then(({ sessions }) => { if (shown) setTitles(new Map(sessions.map(row => [row.sessionId, row.title ?? '']))) }, () => {})
    return () => { shown = false }
  }, [api])
  const place = (chat = '') => chat === api.mainSessionId ? called : places.topics.find(topic => topic.sessionId === chat)?.title || titles.get(chat) || ''
  return <Sheet title={t('Waiting for you')} onClose={onClose}>{afterClose => <SheetScroll>
    {error && <><Hint error>{t('This list could not be updated.')}</Hint><Button label={t('Retry')} onPress={() => void list.refresh()} /></>}
    {!items.length && !error && <Hint>{t('Nothing is waiting for you.')}</Hint>}
    {items.map(item => {
      const Icon = icons[item.kind]
      return <Row key={item.key} onPress={() => afterClose(() => onOpen(item))}><View style={styles.icon}><Icon size={20} color={accent} /></View>
        <View style={x.identity}><Text style={x.title}>{item.title}</Text><Text style={s.meta}>{[t(kinds[item.kind]), item.chat ? place(item.chat) : item.signIn?.account].filter(Boolean).join(' · ')}</Text></View></Row>
    })}
    {running > 0 && <><Text accessibilityRole="header" style={s.sheetTitle}>{t('Running tasks')}</Text>
      {rows.filter(row => row.active).map(row => <Running key={row.id} id={row.id} place={place(row.chats[0])} onPress={row.chats[0] ? () => afterClose(() => onTask(row.chats[0], row.id)) : undefined} />)}</>}
  </SheetScroll>}</Sheet>
}
function Running({ id, place, onPress }: { id: string; place: string; onPress?: () => void }) {
  const { t } = useLocale(), task = useTask(id), [look] = useTeam(task)
  if (!task) return null
  return <Row onPress={onPress}><View style={styles.icon}><Bit look={look} state={taskPose[task.state]} size={30} /></View>
    <View style={x.identity}><Text style={x.title}>{t(task.task.job)}</Text><Text style={[s.meta, { color: ink }]}>{task.task.description}</Text>{!!place && <Text style={s.meta}>{place}</Text>}<TaskStatus task={task} /></View></Row>
}
function Row({ onPress, children }: { onPress?: () => void; children: React.ReactNode }) {
  return <Pressable accessibilityRole="button" accessibilityState={{ disabled: !onPress }} disabled={!onPress} onPress={onPress} style={({ pressed }) => [s.row, styles.row, pressed && s.pressed]}>{children}</Pressable>
}

const styles = StyleSheet.create({
  count: { position: 'absolute', top: 3, right: 1, minWidth: 17, height: 17, paddingHorizontal: 4, borderRadius: 9, alignItems: 'center', justifyContent: 'center', backgroundColor: accent },
  work: { top: undefined, bottom: 3, backgroundColor: '#dfe2e6' }, number: { color: '#fff', fontSize: 10, lineHeight: 13, fontWeight: '700' },
  row: { minHeight: 60, gap: 12, alignItems: 'flex-start', paddingVertical: 8 }, icon: { width: 32, alignItems: 'center', paddingTop: 1 },
})
