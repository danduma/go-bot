import { useEffect, useId, useRef, useState } from 'react'
import { ArrowRight, Check, Network, Pause, Play, Sparkles, CircleAlert, UserRound, MessagesSquare, X } from 'lucide-react'
import { CompanionImage } from '../companions/Companion'
import { companionId } from '../companions/catalog'
import { actorState, actorStates, connectionPath, flowKinds, flowLayout } from './flow'
import type { Bot, Run, TeamFlow as Flow } from './types'
import './flow.css'

type Props = { bots: Bot[]; runs: Run[]; flow: Flow[]; mode: 'auto' | 'open'; t: (key: string) => string; onClose: () => void }

const transferDurationMS = 1000

function TransferParticles({ item, diagramId }: { item: Flow; diagramId: string }) {
  const element = useRef<SVGGElement>(null)
  useEffect(() => {
    // Explicitly begin on arrival: SVG's document timeline can predate newly
    // mounted transfers by minutes. Every event gets one complete playback.
    element.current?.querySelectorAll<SVGAnimationElement>('animate, animateMotion').forEach(animation => animation.beginElement())
  }, [])
  return <g ref={element} className={`team-flow-transfer flow-${item.kind}`} data-from={item.from} data-to={item.to}>
    {[{ actor: item.from, incoming: true }, { actor: item.to, incoming: false }].map(leg => <g key={leg.actor} className="team-flow-particle" data-actor={leg.actor} data-direction={leg.incoming ? 'incoming' : 'outgoing'} opacity="0">
      <circle r="3.2" /><polygon points="5,-2 8,0 5,2" />
      <animate attributeName="opacity" values={leg.incoming ? '1;1;0;0' : '0;0;1;1;0'} keyTimes={leg.incoming ? '0;.49;.5;1' : '0;.49;.5;.98;1'} begin="indefinite" dur={`${transferDurationMS}ms`} />
      <animateMotion begin="indefinite" dur={`${transferDurationMS}ms`} calcMode="linear" keyPoints={leg.incoming ? '1;0;0' : '0;0;1'} keyTimes="0;.5;1" rotate={leg.incoming ? 'auto-reverse' : 'auto'}><mpath href={`#${diagramId}-${leg.actor}`} /></animateMotion>
    </g>)}
  </g>
}

export function TeamFlow({ bots, runs, flow, mode, t, onClose }: Props) {
  const [motion, setMotion] = useState(true), [flashes, setFlashes] = useState<Record<string, number>>({}), [now, setNow] = useState(Date.now)
  const known = useRef<Set<string> | null>(null), diagramId = useId().replace(/:/g, '')
  const members = bots.filter(bot => bot.active), layout = flowLayout(members.map(bot => bot.id))
  const nodes = new Map(layout.nodes.map(node => [node.id, node]))
  const name = (id: string) => id === 'user' ? t('Me') : id === 'room' ? t('Group chat') : id === 'coordinator' ? t('Coordinator') : bots.find(bot => bot.id === id)?.name ?? t('Former member')
  const states = new Map(['coordinator', ...members.map(bot => bot.id)].map(id => [id, actorState(id, runs, flow)]))
  const working = [...states.values()].filter(state => state === 'working').length, waiting = [...states.values()].filter(state => state === 'waiting').length

  useEffect(() => {
    const present = new Set(flow.map(item => item.id)), at = Date.now()
    if (known.current) {
      const added = flow.filter(item => !known.current!.has(item.id))
      if (added.length) { setFlashes(old => ({ ...old, ...Object.fromEntries(added.map(item => [item.id, at + transferDurationMS])) })); setNow(at) }
    }
    known.current = new Set([...(known.current ?? []), ...present].slice(-512))
  }, [flow])
  useEffect(() => {
    const ends = Object.values(flashes)
    if (!ends.length) return
    const timer = setTimeout(() => {
      const at = Date.now(); setNow(at)
      setFlashes(old => Object.fromEntries(Object.entries(old).filter(([, until]) => until > at)))
    }, Math.max(0, Math.min(...ends) - Date.now()) + 16)
    return () => clearTimeout(timer)
  }, [flashes])

  const transfers = flow.filter(item => nodes.has(item.from) && nodes.has(item.to) && item.from !== item.to && (flashes[item.id] ?? 0) > now && !['failed', 'cancelled', 'unknown'].includes(item.state)).slice(-24)
  const recent = flow.slice(-5).reverse()
  const roomActive = transfers.length > 0
  return <aside className={'team-flow-panel' + (motion ? '' : ' motion-paused')} data-mode={mode} aria-label={t('Collaboration flow')}>
    <header className="team-flow-header"><div><span className="team-flow-eyebrow"><Network size={13} />{t('TEAM WORKSPACE')}</span><h3>{t('Collaboration flow')}</h3></div><button type="button" className="icon-button" aria-label={t('Hide collaboration')} onClick={onClose}><X size={16} /></button></header>
    <div className="team-flow-scroll">
      <div className="team-flow-summary"><span className={working ? 'is-working' : ''}><i />{working ? `${working} ${t('working')}` : t('Team at rest')}</span><span>{waiting ? `${waiting} ${t('waiting')}` : `${members.length} ${t('members')}`}</span></div>
      <div className="team-flow-map-window"><div className={'team-flow-map' + (motion ? '' : ' motion-paused')} style={{ height: layout.height }}>
        <svg viewBox={`0 0 320 ${layout.height}`} preserveAspectRatio="none" className="team-flow-connections" aria-hidden="true">
          {layout.nodes.filter(node => node.id !== 'room').map(node => <path key={node.id} id={`${diagramId}-${node.id}`} data-actor={node.id} className="team-flow-spoke" d={connectionPath(nodes.get('room')!, node)} />)}
          {motion && transfers.map(item => <TransferParticles key={item.id} item={item} diagramId={diagramId} />)}
        </svg>
        {layout.nodes.map(node => {
          const status = states.get(node.id) ?? 'ready', label = name(node.id)
          return <div key={node.id} className={`team-flow-node node-${node.id === 'room' ? 'room' : node.id === 'coordinator' ? 'coordinator' : node.id === 'user' ? 'user' : 'bot'} state-${status}${node.id === 'room' && roomActive ? ' is-transferring' : ''}`} data-actor={node.id} style={{ left: `${node.x / 320 * 100}%`, top: `${node.y / layout.height * 100}%` }} title={node.id === 'room' || node.id === 'user' ? label : label + ' · ' + t(actorStates[status])}>
            <div className="team-flow-avatar">{node.id === 'room' ? <MessagesSquare size={23} /> : node.id === 'coordinator' ? <Sparkles size={19} /> : node.id === 'user' ? <UserRound size={18} /> : <CompanionImage id={companionId(bots.find(b=>b.id===node.id)?.avatarId)} />}<i className="team-flow-node-dot" /></div>
            <span className="team-flow-node-name">{label}</span>{bots.find(b=>b.id===node.id)?.title&&<small className="team-flow-node-title">{bots.find(b=>b.id===node.id)?.title}</small>}
          </div>
        })}
      </div></div>
      <div className="team-flow-legend"><span><i className="legend-working" />{t('Working')}</span><span><i className="legend-waiting" />{t('Waiting for reply')}</span><button type="button" onClick={() => setMotion(old => !old)} aria-label={t(motion ? 'Pause animation' : 'Resume animation')} title={t(motion ? 'Pause animation' : 'Resume animation')}>{motion ? <Pause size={12} /> : <Play size={12} />}</button></div>
      <section className="team-flow-recent" aria-label={t('Recent transfers')}><div className="team-flow-section-heading"><h4>{t('Recent transfers')}</h4><span>{t('Direction only')}</span></div>
        {recent.length ? <ol>{recent.map(item => <li key={item.id} className={(flashes[item.id] ?? 0) > now ? 'is-new' : ''}><span className={`team-flow-event-icon flow-${item.kind}`}><ArrowRight size={13} /></span><div><p><span>{name(item.from)}</span><ArrowRight size={11} /><span>{name(item.to)}</span></p><small>{t(flowKinds[item.kind])}<span>·</span>{new Date(item.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })}</small></div>{['applied', 'published', 'user', 'received'].includes(item.state) && <Check size={12} className="team-flow-delivered" aria-label={t('Delivered')} />}{['failed', 'cancelled', 'unknown'].includes(item.state) && <CircleAlert size={12} className="team-flow-warning" aria-label={t('Needs attention')} />}</li>)}</ol> : <div className="team-flow-empty"><span><Network size={19} /></span><p>{t('Connections appear as your team collaborates.')}</p></div>}
      </section>
      <div className="team-flow-roster"><div className="team-flow-section-heading"><h4>{t('Member status')}</h4><span>{states.size}</span></div>{[...states].map(([id, status]) => <div key={id}><i className={`state-${status}`} /><span>{name(id)}</span><small>{t(actorStates[status])}</small></div>)}</div>
    </div>
  </aside>
}
