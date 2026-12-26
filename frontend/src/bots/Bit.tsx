import { useLayoutEffect, useRef } from 'react'
import { Actor, FRAME, LAYERS, VIEW, encode, type BotState, type Character } from './bits'
import { useChief } from './ChiefContext'
import './bots.css'

type Painter = { visible: boolean; paint: (t: number) => void }
// One clock draws every bot on the page; those off screen stop.
const live = new Set<Painter>()
let pending = 0, last = 0
const now = () => performance.now() / 1000
function tick() {
  const t = now()
  if (t - last >= FRAME) { last = t; for (const painter of live) if (painter.visible) painter.paint(t) }
  pending = live.size ? requestAnimationFrame(tick) : 0
}
const painters = new WeakMap<Element, Painter>()
const seen = typeof IntersectionObserver === 'undefined' ? undefined : new IntersectionObserver(entries => {
  for (const entry of entries) { const painter = painters.get(entry.target); if (painter) painter.visible = entry.isIntersecting }
})
const quiet = typeof matchMedia === 'undefined' ? undefined : matchMedia('(prefers-reduced-motion: reduce)')

export type BitProps = { look: Character; state?: BotState; size?: number; still?: boolean; shifts?: boolean; className?: string }
/** One bot. A new look morphs into place; `still` draws a resting pose, for lists and history. */
export function Bit({ look, state = 'idle', size = 36, still = false, shifts = false, className }: BitProps) {
  const svg = useRef<SVGSVGElement>(null), actor = useRef<Actor>(undefined), paint = useRef<(t: number) => void>(undefined)
  const compact = size <= 30, code = encode(look)
  useLayoutEffect(() => {
    const node = svg.current!, paths = [...node.querySelectorAll('path')], drawn: Record<string, string>[] = paths.map(() => ({}))
    if (!actor.current) { actor.current = new Actor(look, state, shifts); actor.current.begin(now()) }
    const draw = paint.current = (t: number) => {
      const frame = actor.current!.frame(t, { compact, still: still || quiet?.matches })
      node.style.setProperty('--body', frame.body)
      const paintOf = (value = 'none') => value === 'bit' ? `var(--bit, ${frame.bit})` : value
      frame.layers.forEach((layer, i) => {
        const next: Record<string, string> = { d: layer.d, transform: layer.transform ?? '', fill: paintOf(layer.fill), stroke: paintOf(layer.stroke), 'stroke-width': String(layer.width ?? 0), opacity: String(layer.opacity ?? 1) }
        for (const name in next) if (drawn[i][name] !== next[name]) paths[i].setAttribute(name, drawn[i][name] = next[name])
      })
    }
    draw(now())
    if (still) return
    const painter = { visible: true, paint: draw }
    painters.set(node, painter); live.add(painter); seen?.observe(node)
    pending ||= requestAnimationFrame(tick)
    return () => { live.delete(painter); seen?.unobserve(node) }
  }, [compact, still])
  useLayoutEffect(() => {
    actor.current!.bot = look; actor.current!.shifts = shifts; actor.current!.set(state, now())
    paint.current!(now())
  }, [code, look.id, state, shifts])
  return <svg ref={svg} viewBox={VIEW} width={size} height={size} aria-hidden="true" className={className ? 'bit-icon ' + className : 'bit-icon'} data-look={code} data-state={state}>
    {Array.from({ length: LAYERS }, (_, i) => <path key={i} strokeLinecap="round" />)}
  </svg>
}

/** The main bot, as the user set it up. Only where `shifts` is given may it take other shapes, if the user allows it. */
export function ChiefBit({ shifts = false, ...props }: Omit<BitProps, 'look'>) {
  const chief = useChief()
  return <Bit {...props} look={chief.look} shifts={shifts && chief.shifts} />
}
