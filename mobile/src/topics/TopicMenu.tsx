import { useEffect, useState } from 'react'
import { StyleSheet, Switch, Text, View } from 'react-native'
import { CalendarDays, Goal as GoalIcon, MessageCircle } from 'lucide-react-native'
import { useKnownApps } from '../../../frontend/src/apps/placesContext'
import { boardApi } from '../../../frontend/src/board/board'
import { dutyProblem, type Duty, type Topic } from '../../../frontend/src/tasks/duties'
import { scheduleGroup, scheduleTime } from '../../../frontend/src/tasks/schedules'
import { byTopic } from '../../../frontend/src/topics/filter'
import { useTopics } from '../../../frontend/src/topics/useTopics'
import { ApiError, type Controller } from '../api'
import { appIcon } from '../appIcons'
import { MenuRow } from '../apps/AppHistory'
import { useLocale } from '../locale'
import { danger, Hint, ink, s, Sheet, SheetScroll } from '../ui'

export type TopicGo = { chat: (id: string) => void; goals: (topic: string) => void; tasks: (topic: string) => void; app: (id: string) => void }

/** Opens from the header of a topic's chats, and leads to what belongs to the topic. */
export function TopicSheet({ api, topic, chat, go, close }: { api: Controller; topic: Topic; chat: string; go: TopicGo; close: () => void }) {
  const { t } = useLocale(), apps = byTopic(useKnownApps(), topic.slug)
  const [goals, setGoals] = useState<number>(), [tasks, setTasks] = useState<number>(), [failed, setFailed] = useState(false)
  useEffect(() => {
    let shown = true
    const problem = () => { if (shown) setFailed(true) }
    boardApi((path, init) => api.request(path, init)).load().then(board => { if (shown) setGoals(byTopic(board.goals, topic.slug).filter(goal => !goal.done).length) }).catch(problem)
    api.schedules().then(page => { if (shown) setTasks(byTopic(page.tasks ?? [], topic.slug).filter(task => scheduleGroup(task) === 'upcoming').length) }).catch(problem)
    return () => { shown = false }
  }, [api, topic.slug])
  const count = (value?: number) => value === undefined ? '' : ' (' + value + ')'
  return <Sheet title={topic.title} onClose={close}>{afterClose => <SheetScroll>
    <Hint error>{failed ? t('Some of this could not be loaded.') : ''}</Hint>
    <View>
      {chat !== topic.sessionId && <MenuRow icon={MessageCircle} label={t('Chat of the topic')} onPress={() => afterClose(() => go.chat(topic.sessionId))} />}
      <MenuRow icon={GoalIcon} label={t('Goals') + count(goals)} onPress={() => afterClose(() => go.goals(topic.slug))} />
      <MenuRow icon={CalendarDays} label={t('Tasks') + count(tasks)} onPress={() => afterClose(() => go.tasks(topic.slug))} />
      {apps.map(app => <MenuRow key={app.id} icon={appIcon(app.type)} label={app.title + (app.tile ? ' · ' + app.tile : '')} onPress={() => afterClose(() => go.app(app.id))} />)}
    </View>
    <Text accessibilityRole="header" style={styles.section}>{t('Duties')}</Text>
    {topic.duties.length ? topic.duties.map(duty => <DutySwitch key={duty.path} api={api} duty={duty} />) : <Hint>{t('No duties yet. Tell Kami what to do here without being asked.')}</Hint>}
  </SheetScroll>}</Sheet>
}

function DutySwitch({ api, duty }: { api: Controller; duty: Duty }) {
  const { t, language } = useLocale(), topics = useTopics(), last = duty.lastResult
  // The switch shows what was chosen until the list from the Host says the same.
  const [chosen, setChosen] = useState<boolean>(), [problem, setProblem] = useState('')
  const paused = chosen ?? duty.paused
  useEffect(() => { setChosen(undefined) }, [duty])
  async function change(next: boolean) {
    setChosen(next); setProblem('')
    try { await api.pauseDuty(duty, next) }
    catch (error) { setChosen(undefined); setProblem(dutyProblem(error instanceof ApiError ? error.code : undefined)) }
    topics.refresh()
  }
  return <View style={styles.duty}>
    <View style={{ flex: 1, gap: 2 }}>
      <Text style={styles.title}>{duty.title}</Text>
      <Text style={s.meta}>{t(paused ? 'Paused' : 'Active')} · {duty.when === 'news' ? t('When something new comes in') : duty.nextRun && !paused ? t('Next run') + ' ' + scheduleTime(duty.nextRun, language) : duty.schedule}</Text>
      {!!duty.problem && <Text accessibilityLiveRegion="polite" style={[s.meta, { color: danger }]}>{t('This duty cannot run.')} {t(duty.problem)}</Text>}
      <Text numberOfLines={4} style={s.meta}>{last ? [t('Last result'), t(last.outcome === 'failed' ? 'Failed' : 'Completed'), scheduleTime(last.at, language), last.error || last.text].filter(Boolean).join(' · ') : t('No result yet')}</Text>
      {!!problem && <Hint error>{t(problem)}</Hint>}
    </View>
    <Switch accessibilityLabel={t('Run this duty: {name}', { name: duty.title })} value={!paused} disabled={chosen !== undefined} onValueChange={on => void change(!on)} />
  </View>
}

const styles = StyleSheet.create({
  section: { color: ink, fontSize: 16, lineHeight: 22, fontWeight: '600', marginTop: 4 },
  duty: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 14, paddingVertical: 10, borderRadius: 16, backgroundColor: '#fff' },
  title: { color: ink, fontSize: 16, lineHeight: 22, fontWeight: '500' },
})
