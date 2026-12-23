import { useEffect, useMemo, useState } from 'react'
import { ActivityIndicator, Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native'
import { ChevronRight, Library, Plus, Users } from 'lucide-react-native'
import { availableTeams, teamPath, type Team, type TeamView, type TeamWatch } from '../../../frontend/src/team/types'
import { latestRun } from '../../../frontend/src/latestRun'
import type { Controller } from '../api'
import { BotAvatar, ChiefBit } from '../Bit'
import { botState } from '../../../frontend/src/bots/looks'
import { useLocale } from '../locale'
import { Button, Hint, ink, muted, s } from '../ui'

/** Every bot in one place: a tap opens a private chat, or the team's group chat. */
export function BotsScreen({ api, active, watch, topInset, bottomInset, open, add }: {
  api: Controller; active: boolean; watch: TeamWatch; topInset: number; bottomInset: number
  open: (team: string, conversation?: string) => void; add: (action: 'create' | 'definitions') => void
}) {
  const { t } = useLocale()
  const [teams, setTeams] = useState<{ team: Team; view?: TeamView }[]>(), [error, setError] = useState(''), [pulling, setPulling] = useState(false)
  const load = useMemo(() => latestRun(async () => {
    try {
      const found = availableTeams((await api.request<{ teams: Team[] }>('/v1/teams')).teams).filter(team => !team.archived && !team.deleting)
      setTeams(await Promise.all(found.map(async team => ({ team, view: await api.request<TeamView>(teamPath(team.id)).catch(() => undefined) }))))
      setError('')
    } catch { setError('Could not load teams.') }
  }), [api])
  useEffect(() => {
    if (!active) return
    void load()
    const abort = new AbortController()
    void watch('', abort.signal, event => { if (['changed', 'deleted', 'resync'].includes(event.type)) void load() })
    return () => abort.abort()
  }, [active, load, watch])
  return <ScrollView style={{ flex: 1, backgroundColor: '#fff' }} contentContainerStyle={[styles.page, { paddingTop: topInset + 8, paddingBottom: bottomInset + 20 }]}
    refreshControl={<RefreshControl refreshing={pulling} progressViewOffset={topInset + 60} onRefresh={() => { setPulling(true); void load().finally(() => setPulling(false)) }} />}>
    <View style={{ alignItems: 'center' }}><ChiefBit state="idle" still={!active} size={84} /></View>
    <Text accessibilityRole="header" style={styles.title}>{t('Bots')}</Text>
    <Hint error>{t(error)}</Hint>
    {!teams && !error && <ActivityIndicator color={muted} />}
    {teams && !teams.length && <Text style={styles.detail}>{t('No teams yet.')}</Text>}
    {teams?.map(({ team, view }) => <View key={team.id} style={{ gap: 2 }}>
      <Row round icon={<Users size={25} color={ink} strokeWidth={1.7} />} title={team.name} detail={view?.bots.filter(bot => bot.active).map(bot => bot.name).join(', ')} onPress={() => open(team.id)} />
      {view?.bots.filter(bot => bot.active).map(bot => <Row key={bot.id} icon={<BotAvatar bot={bot} size={46} state={active ? botState(bot.id, view.runs) : undefined} />} title={bot.name} detail={bot.title}
        onPress={() => open(team.id, view.conversations.find(row => row.kind === 'direct' && row.botId === bot.id)?.id)} />)}
    </View>)}
    <View style={{ gap: 10, marginTop: 8 }}>
      <Button label={t('Create team')} onPress={() => add('create')}><Plus size={18} color={ink} /></Button>
      <Button label={t('Definitions')} onPress={() => add('definitions')}><Library size={18} color={ink} /></Button>
    </View>
  </ScrollView>
}

function Row({ icon, round, title, detail, onPress }: { icon: React.ReactNode; round?: boolean; title: string; detail?: string; onPress: () => void }) {
  return <Pressable accessibilityRole="button" onPress={onPress} style={({ pressed }) => [styles.row, pressed && s.pressed]}>
    <View style={[styles.icon, round && { backgroundColor: '#f1f2f3' }]}>{icon}</View>
    <View style={{ flex: 1, gap: 2 }}><Text numberOfLines={1} style={styles.name}>{title}</Text>{!!detail && <Text numberOfLines={2} style={styles.detail}>{detail}</Text>}</View>
    <ChevronRight size={18} color={muted} />
  </Pressable>
}
const styles = StyleSheet.create({
  page: { paddingHorizontal: 20, gap: 16, width: '100%', maxWidth: 620, alignSelf: 'center', flexGrow: 1 },
  title: { color: ink, fontSize: 28, lineHeight: 36, fontWeight: '600', letterSpacing: -.5 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 14, minHeight: 66, paddingVertical: 8 },
  icon: { width: 46, height: 46, borderRadius: 23, alignItems: 'center', justifyContent: 'center' },
  name: { color: ink, fontSize: 17, lineHeight: 23, fontWeight: '600' },
  detail: { color: muted, fontSize: 14, lineHeight: 20 },
})
