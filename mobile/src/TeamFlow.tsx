import { useCallback, useEffect, useRef, useState } from 'react'
import { Animated, AppState, Easing, ScrollView, StyleSheet, Text, useWindowDimensions, View } from 'react-native'
import Svg, { Path } from 'react-native-svg'
import { ArrowRight, MessagesSquare, Network, Pause, Play, Sparkles, UserRound } from 'lucide-react-native'
import { actorState, actorStates, connectionPath, transferPoint, flowKinds, flowLayout, type FlowNode } from '../../frontend/src/team/flow'
import type { Bot, Run, TeamFlow as Flow } from '../../frontend/src/team/types'
import { CompanionImage } from './Companion'
import { companionId } from '../../frontend/src/companions/catalog'
import { useLocale } from './locale'
import { IconButton, Sheet, ink, line, muted, useReducedMotion } from './ui'

const purple = '#8973bd'
const stateColors = { ready: '#c5c5ce', working: purple, queued: purple, waiting: '#bb9256', attention: '#be7972' }
const transferColors: Record<Flow['kind'], string> = { input: purple, send: purple, ask: '#bb9256', reply: '#489187', post: purple, handoff: '#688eb2', status: muted }

// A single native-driver animation samples the two existing spokes. No extra
// communication line, loop, network request or execution control is created.
function Packet({ item, room, from, to, width, onDone }: { item: Flow; room: FlowNode; from: FlowNode; to: FlowNode; width: number; onDone: (id: string) => void }) {
  const progress = useRef(new Animated.Value(0)).current
  useEffect(() => {
    const animation = Animated.timing(progress, { toValue: 1, duration: 1000, easing: Easing.linear, useNativeDriver: true })
    animation.start(({ finished }) => { if (finished) onDone(item.id) })
    return () => animation.stop()
  }, [item.id, onDone, progress])
  const steps = Array.from({ length: 41 }, (_, i) => i / 40)
  const points = steps.map(t => transferPoint(room, from, to, t))
  const color = transferColors[item.kind]
  return <Animated.View pointerEvents="none" accessible={false} testID="team-flow-particle" style={[styles.packet, {
    opacity: progress.interpolate({ inputRange: [0, .92, 1], outputRange: [1, 1, 0] }),
    transform: [
      { translateX: progress.interpolate({ inputRange: steps, outputRange: points.map(p => p.x / 320 * width - 6) }) },
      { translateY: progress.interpolate({ inputRange: steps, outputRange: points.map(p => p.y - 5) }) },
      { rotate: progress.interpolate({ inputRange: steps, outputRange: points.map(p => `${p.angle}deg`) }) },
    ],
  }]}><View style={[styles.light, { backgroundColor: color }]} /><View style={[styles.direction, { borderLeftColor: color }]} /></Animated.View>
}

type Props = { bots: Bot[]; runs: Run[]; flow: Flow[]; onClose: () => void }
export function TeamFlowSheet({ bots, runs, flow, onClose }: Props) {
  const { t } = useLocale(), viewport = useWindowDimensions(), reduced = useReducedMotion()
  const [motion, setMotion] = useState(true), [appState, setAppState] = useState(AppState.currentState)
  const [packets, setPackets] = useState<Flow[]>([]), [width, setWidth] = useState(Math.max(240, viewport.width - 64))
  const known = useRef(new Set(flow.map(item => item.id)))
  const members = bots.filter(bot => bot.active), layout = flowLayout(members.map(bot => bot.id))
  const nodes = new Map(layout.nodes.map(node => [node.id, node])), room = nodes.get('room')!
  const enabled = motion && !reduced && appState === 'active'
  const name = (id: string) => id === 'user' ? t('Me') : id === 'room' ? t('Group chat') : id === 'coordinator' ? t('Coordinator') : bots.find(bot => bot.id === id)?.name ?? t('Former member')
  const states = new Map(['coordinator', ...members.map(bot => bot.id)].map(id => [id, actorState(id, runs, flow)]))
  const working = [...states.values()].filter(value => value === 'working').length
  const waiting = [...states.values()].filter(value => value === 'waiting').length
  const recent = flow.slice(-5).reverse()
  const done = useCallback((id: string) => setPackets(old => old.filter(item => item.id !== id)), [])

  useEffect(() => { const listener = AppState.addEventListener('change', setAppState); return () => listener.remove() }, [])
  useEffect(() => { if (!enabled) setPackets([]) }, [enabled])
  useEffect(() => {
    const added = flow.filter(item => !known.current.has(item.id))
    known.current = new Set([...known.current, ...flow.map(item => item.id)].slice(-512))
    if (!enabled) return
    const fresh = added.filter(item => nodes.has(item.from) && nodes.has(item.to) && item.from !== item.to && !['failed', 'cancelled', 'unknown'].includes(item.state))
    if (fresh.length) setPackets(old => [...old, ...fresh].slice(-24))
  }, [flow, enabled])

  return <Sheet title={t('Collaboration flow')} onClose={onClose}>
    <View style={{ height: Math.max(120, viewport.height * .7 - 84) }}>
      <ScrollView testID="team-flow-scroll" contentContainerStyle={styles.content} showsVerticalScrollIndicator={false}>
        <View style={styles.summary}><Text style={styles.caption}>{working ? `${working} ${t('working')}` : t('Team at rest')}</Text><Text style={styles.caption}>{waiting ? `${waiting} ${t('waiting')}` : `${members.length} ${t('members')}`}</Text></View>
        <View style={styles.mapWindow}>
          <ScrollView nestedScrollEnabled style={{ maxHeight: 350 }} showsVerticalScrollIndicator={layout.height > 350}>
            <View testID="team-flow-map" onLayout={event => { if (event.nativeEvent.layout.width > 0) setWidth(event.nativeEvent.layout.width) }} style={{ height: layout.height }}>
              <Svg width="100%" height={layout.height} viewBox={`0 0 320 ${layout.height}`} preserveAspectRatio="none" accessible={false}>
                {layout.nodes.filter(node => node.id !== 'room').map(node => <Path key={node.id} testID={`team-flow-spoke-${node.id}`} d={connectionPath(room, node)} fill="none" stroke={line} strokeWidth={1.2} />)}
              </Svg>
              {enabled && packets.filter(item => nodes.has(item.from) && nodes.has(item.to)).map(item => <Packet key={item.id} item={item} room={room} from={nodes.get(item.from)!} to={nodes.get(item.to)!} width={width} onDone={done} />)}
              {layout.nodes.map(node => {
                const isRoom = node.id === 'room', isUser = node.id === 'user', status = states.get(node.id) ?? 'ready', size = isRoom ? 52 : 38
                const label = name(node.id)
                return <View key={node.id} accessible accessibilityLabel={label + (!isRoom && !isUser ? ` · ${t(actorStates[status])}` : '')} style={[styles.node, { left: node.x / 320 * width - size / 2, top: node.y - size / 2, width: size, height: size }]}>
                  <View style={[styles.avatar, isRoom && styles.room, { width: size, height: size, borderColor: !isRoom && status !== 'ready' ? stateColors[status] : line }]}>
                    {isRoom ? <MessagesSquare size={23} color={purple} /> : isUser ? <UserRound size={18} color={muted} /> : node.id === 'coordinator' ? <Sparkles size={19} color={purple} /> : <CompanionImage character={companionId(bots.find(b=>b.id===node.id)?.avatarId)} style={{ width: 28, height: 28 }} />}
                    {!isRoom && !isUser && <View style={[styles.dot, { backgroundColor: stateColors[status] }]} />}
                  </View>
                  <View style={[styles.nodeLabel, isUser && styles.userLabel, isRoom && styles.roomLabel]}><Text numberOfLines={1} style={[styles.name, (isRoom || node.id === 'coordinator') && { fontWeight: '600' }]}>{label}</Text>{!isRoom && !isUser && <Text style={styles.status}>{bots.find(b=>b.id===node.id)?.title || t(actorStates[status])}</Text>}</View>
                </View>
              })}
            </View>
          </ScrollView>
        </View>
        <View style={styles.legend}><View style={styles.legendItem}><View style={[styles.legendDot, { backgroundColor: purple }]} /><Text style={styles.caption}>{t('Working')}</Text></View><View style={styles.legendItem}><View style={[styles.legendDot, { backgroundColor: stateColors.waiting }]} /><Text style={styles.caption}>{t('Waiting for reply')}</Text></View><IconButton label={t(motion ? 'Pause animation' : 'Resume animation')} accessibilityState={{ selected: !motion }} onPress={() => setMotion(old => !old)}><View>{motion ? <Pause size={16} color={muted} /> : <Play size={16} color={muted} />}</View></IconButton></View>
        <View style={styles.section}><Text style={styles.sectionTitle}>{t('Recent transfers')}</Text><Text style={styles.caption}>{t('Direction only')}</Text></View>
        {recent.length ? recent.map(item => <View key={item.id} style={styles.transfer}><View style={[styles.transferIcon, { backgroundColor: '#f0edf6' }]}><ArrowRight size={15} color={transferColors[item.kind]} /></View><View style={{ flex: 1, minWidth: 0 }}><View style={styles.route}><Text numberOfLines={1} style={styles.routeName}>{name(item.from)}</Text><ArrowRight size={12} color={muted} /><Text numberOfLines={1} style={styles.routeName}>{name(item.to)}</Text></View><Text style={styles.caption}>{t(flowKinds[item.kind])} · {new Date(item.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })}</Text></View></View>) : <View style={styles.empty}><Network size={20} color={muted} /><Text style={[styles.caption, { flex: 1 }]}>{t('Connections appear as your team collaborates.')}</Text></View>}
      </ScrollView>
    </View>
  </Sheet>
}

const styles = StyleSheet.create({
  content: { paddingHorizontal: 4, paddingBottom: 12, gap: 12 },
  caption: { fontSize: 11, color: muted, lineHeight: 16 },
  summary: { flexDirection: 'row', justifyContent: 'space-between', gap: 12 },
  mapWindow: { borderRadius: 18, backgroundColor: '#fafafa', paddingHorizontal: 4, overflow: 'hidden' },
  packet: { position: 'absolute', left: 0, top: 0, width: 12, height: 10, zIndex: 1, overflow: 'visible' },
  light: { position: 'absolute', left: 3, top: 2, width: 6, height: 6, borderRadius: 3 },
  direction: { position: 'absolute', left: 11, top: 2, borderLeftWidth: 4, borderTopWidth: 3, borderBottomWidth: 3, borderTopColor: 'transparent', borderBottomColor: 'transparent' },
  node: { position: 'absolute', zIndex: 2 },
  avatar: { borderRadius: 30, borderWidth: 1, backgroundColor: '#fafafa', alignItems: 'center', justifyContent: 'center' },
  room: { borderColor: '#d3c9e9', backgroundColor: '#f2eff8' },
  dot: { position: 'absolute', right: -1, bottom: -1, width: 9, height: 9, borderWidth: 2, borderColor: '#fafafa', borderRadius: 5 },
  nodeLabel: { position: 'absolute', top: '100%', paddingTop: 6, width: 112, left: -37, alignItems: 'center' },
  userLabel: { width: 60, left: -11 },
  roomLabel: { width: 84, left: -16 },
  name: { fontSize: 11, color: ink, textAlign: 'center' },
  status: { fontSize: 9, color: muted, lineHeight: 14 },
  legend: { flexDirection: 'row', alignItems: 'center', gap: 12 },
  legendItem: { flexDirection: 'row', alignItems: 'center', gap: 5 },
  legendDot: { width: 5, height: 5, borderRadius: 3 },
  section: { flexDirection: 'row', justifyContent: 'space-between', alignItems: 'center', marginTop: 2 },
  sectionTitle: { fontSize: 13, color: ink, fontWeight: '600' },
  transfer: { flexDirection: 'row', gap: 10, alignItems: 'center', paddingVertical: 9, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: line },
  transferIcon: { width: 28, height: 28, borderRadius: 8, alignItems: 'center', justifyContent: 'center' },
  route: { flexDirection: 'row', alignItems: 'center', gap: 6, marginBottom: 3 },
  routeName: { color: ink, fontSize: 12, flexShrink: 1 },
  empty: { flexDirection: 'row', alignItems: 'center', gap: 12, padding: 14, borderRadius: 12, borderWidth: 1, borderColor: line, borderStyle: 'dashed' },
})
