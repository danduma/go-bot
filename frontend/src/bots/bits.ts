// Bits: every bot is one body, one eye and one antenna whose tip, the "bit", is its job.
// sample() is a pure function of time and returns plain numbers and path strings,
// so the same engine feeds DOM SVG (Bit.tsx) and react-native-svg (mobile/src/Bit.tsx).
type Point = [number, number]
type BitPose = { x: number; y: number; s: number; sx: number; sy: number; rot: number; o: number; z: number; lens: number }
type BodyPose = { x: number; y: number; rot: number; sx: number; sy: number }
type Pose = { b: Partial<BitPose>; m?: Partial<BodyPose>; look?: Point; follow?: number; wide?: number }
type Verb = { every: number; f: (p: number) => Pose }
type Clock = { state: BotState; since: number; from?: BotState; fromSince?: number; fromBot?: Character }
export type Layer = { d: string; transform?: string; fill?: string; stroke?: string; width?: number; opacity?: number }
export type Look = { body: BodyId; bit: TipId; verb: VerbId; colour: ColourId }
/** A look plus the id that seeds its blinks and glances. */
export type Character = Look & { id: string }
export type BotState = 'idle' | 'thinking' | 'working' | 'waiting' | 'blocked' | 'done'

const TAU = Math.PI * 2, N = 72
const clamp = (v: number, a = 0, b = 1) => Math.min(b, Math.max(a, v))
const lerp = (a: number, b: number, k: number) => a + (b - a) * k
const smooth = (k: number) => (k = clamp(k), k * k * (3 - 2 * k))
const hump = (p: number, a: number, b: number) => p <= a || p >= b ? 0 : Math.sin(Math.PI * (p - a) / (b - a)) ** 2
const sin = Math.sin, cos = Math.cos

// ---------- shapes: every outline is N radii, so any shape can morph into any other
const ring = (f: (angle: number) => number) => Array.from({ length: N }, (_, i) => f(i / N * TAU))
const soften = (r: number[], sigma: number) => {
  const reach = Math.ceil(sigma * 3), w: number[] = []
  for (let k = -reach; k <= reach; k++) w.push(Math.exp(-k * k / (2 * sigma * sigma)))
  const sum = w.reduce((a, b) => a + b, 0)
  return r.map((_, i) => w.reduce((a, q, k) => a + q * r[(i + k - reach + N) % N], 0) / sum)
}
const poly = (pts: Point[], sigma = 2.2) => soften(ring(a => {
  const dx = cos(a), dy = sin(a); let best = 0
  pts.forEach(([x1, y1], i) => {
    const [x2, y2] = pts[(i + 1) % pts.length], ex = x2 - x1, ey = y2 - y1, d = dx * ey - dy * ex
    if (Math.abs(d) < 1e-9) return
    const s = (x1 * ey - y1 * ex) / d, u = (x1 * dy - y1 * dx) / d
    if (s > 0 && u >= -1e-6 && u <= 1 + 1e-6) best = Math.max(best, s)
  })
  return best
}), sigma)
const ngon = (k: number, turn = -Math.PI / 2, sigma?: number) => poly(Array.from({ length: k }, (_, i): Point => [cos(turn + i / k * TAU), sin(turn + i / k * TAU)]), sigma)
const star = (k: number, inner: number, sigma?: number) => poly(Array.from({ length: k * 2 }, (_, i): Point => { const r = i % 2 ? inner : 1, a = -Math.PI / 2 + i / k * Math.PI; return [cos(a) * r, sin(a) * r] }), sigma)
const box = (w: number, h: number, n = 4.5) => ring(a => (Math.abs(cos(a) / w) ** n + Math.abs(sin(a) / h) ** n) ** (-1 / n))
const blobs = (list: [number, number, number][], sigma = 1) => soften(ring(a => Math.max(...list.map(([x, y, r]) => {
  const b = x * cos(a) + y * sin(a), d = b * b - (x * x + y * y) + r * r
  return d < 0 ? 0 : b + Math.sqrt(d)
}))), sigma)
const petals = (k: number, depth: number, turn = 0) => ring(a => 1 + depth * cos(k * (a + turn)))
const UP = -Math.PI / 2
// Equal area, so a star and a circle carry the same visual weight in a list.
const even = (r: number[]) => { const k = Math.sqrt(N / r.reduce((a, v) => a + v * v, 0)); return r.map(v => v * k) }
const table = <K extends string>(o: Record<K, number[]>) => Object.fromEntries(Object.entries<number[]>(o).map(([k, v]) => [k, even(v)])) as Record<K, number[]>

const flat = (pts: Point[], sigma = 1.7) => poly(pts, sigma)
export const BODIES = table({
  // the chief of staff: a plain, crisp square
  square: box(1, 1, 7),
  // build: squares
  block: box(1, 1, 5), slab: box(1.24, .84, 5), tower: box(.84, 1.12, 5), trap: flat([[-1.1, .85], [-.68, -.85], [.68, -.85], [1.1, .85]]), house: flat([[-.92, .9], [-.92, -.2], [0, -1.05], [.92, -.2], [.92, .9]]), step: flat([[-1, .95], [-1, -.95], [.22, -.95], [.22, -.3], [1, -.3], [1, .95]], 1.3),
  // look: facets
  peak: flat([[-1.15, .85], [0, -1.1], [1.15, .85]], 2.4), gem: flat([[-1.05, -.25], [-.6, -.85], [.6, -.85], [1.05, -.25], [0, 1.1]], 1.5), hex: ngon(6, 0, 1.6), pent: ngon(5, UP, 1.8), dome: flat([[-1.1, .75], [-1.02, -.05], [-.72, -.6], [-.25, -.88], [.25, -.88], [.72, -.6], [1.02, -.05], [1.1, .75]]), slant: flat([[-.72, -.85], [1.2, -.85], [.72, .85], [-1.2, .85]], 1.4),
  // words: paper
  page: flat([[-.85, 1], [-.85, -1], [.3, -1], [.85, -.45], [.85, 1]], 1.3), bubble: flat([[-1.1, .6], [-1.1, -.8], [1.1, -.8], [1.1, .6], [-.25, .6], [-.8, 1.25], [-.75, .6]], 1.2), ribbon: flat([[-.8, 1.1], [-.8, -1], [.8, -1], [.8, 1.1], [0, .62]], 1.3), tag: flat([[-1, -.78], [.35, -.78], [1.15, 0], [.35, .78], [-1, .78]], 1), leaf: flat([[-.95, .95], [-.95, -.35], [-.35, -.95], [.95, -.95], [.95, .35], [.35, .95]], 1.8),
  // show: points
  spark: star(4, .56, 2.4), play: ngon(3, 0, 2.8), star: star(5, .62, 1.9), shield: flat([[-.95, -.85], [.95, -.85], [.9, .25], [0, 1.1], [-.9, .25]]),
  // reach: petals
  clover: petals(4, .17, Math.PI / 4), burst: petals(10, .065), flower: petals(6, .13), cloud: blobs([[-.68, .25, .52], [.68, .25, .54], [0, .25, .64], [-.28, -.32, .56], [.36, -.2, .52]], .8), heart: blobs([[-.45, -.32, .62], [.45, -.32, .62], [0, .1, .62], [0, .5, .4], [0, .78, .2]], 1.2),
  // help: soft and sturdy
  toast: flat([[-.85, 1], [-.85, -.12], [-1.12, -.42], [-.95, -.95], [.95, -.95], [1.12, -.42], [.85, -.12], [.85, 1]], 1.2), plus: flat([[-.42, -1], [.42, -1], [.42, -.42], [1, -.42], [1, .42], [.42, .42], [.42, 1], [-.42, 1], [-.42, .42], [-1, .42], [-1, -.42], [-.42, -.42]], 1.6), arch: flat([[-.85, 1], [-.85, -.25], [-.6, -.75], [0, -1], [.6, -.75], [.85, -.25], [.85, 1]], 1.3), pot: flat([[-1.1, -.8], [1.1, -.8], [.72, .85], [-.72, .85]], 1.5), cushion: flat([[-1.05, -1], [0, -.74], [1.05, -1], [.8, 0], [1.05, 1], [0, .74], [-1.05, 1], [-.8, 0]], 1.5), capsule: box(1.32, .76, 3),
})
// Where the eye sits. Its size comes from the room each body has there.
export type BodyId = keyof typeof BODIES
const FIT: Partial<Record<BodyId, Point>> = { play: [-6, 1], peak: [0, 8], gem: [0, -4], shield: [0, -2], house: [0, 6], step: [-3, 6], trap: [0, 5], pot: [0, 0], ribbon: [0, -2], bubble: [0, -3], tag: [-3, 1], heart: [0, -2], star: [0, 2], spark: [0, 1], slant: [0, 2], toast: [0, 3], cushion: [0, 1], plus: [0, 1], page: [-1, 3], flower: [0, 2], leaf: [0, 1], cloud: [0, 4] }
const roomAt = (r: number[], x: number, y: number) => Math.min(...r.map((v, i) => Math.hypot(v * 29 * cos(i / N * TAU) - x, v * 29 * sin(i / N * TAU) - y)))

// Antenna tips stay alike on purpose: a dot for everyone, a ring for bots that inspect, a leaf for the gardener.
export const BITS = table({ dot: ring(() => 1), ring: ring(() => 1), leaf: poly([[-1, 1], [-.9, -.3], [.2, -.95], [1, -1], [.95, -.2], [.3, .9]], 2.5) })

export type TipId = keyof typeof BITS

// body, deep (eyes and bit)
export const COLOURS = {
  // the chief of staff's own; other bots only wear it when the user picks it
  amethyst: ['#9a5be0', '#2d0f55'],
  coral: ['#ff8a75', '#5a1a17'], tangerine: ['#ffa64d', '#5c2a05'], butter: ['#ffd05a', '#573a00'], lime: ['#b9d95b', '#2f4208'],
  mint: ['#6fd6a8', '#0c4431'], teal: ['#56cbd0', '#07414a'], sky: ['#7cbcff', '#0f3264'], iris: ['#a996f5', '#2b1d68'], orchid: ['#e59ae8', '#561b5b'], rose: ['#ff9dbb', '#64183a'], stone: ['#c9c2b8', '#3a332b'],
} satisfies Record<string, [string, string]>
export type ColourId = keyof typeof COLOURS

// ---------- verbs: what the job looks like. p runs 0..1 over `every` seconds.
// b = bit pose, m = body motion. The eyes follow the bit on their own.
const VERBS = {
  type: { every: 2.2, f: (p: number): Pose => { const n = Math.min(5, Math.floor(p * 6.6)), u = p * 6.6 - Math.floor(p * 6.6), back = smooth((p - .86) / .14); const x = lerp(-20 + n * 8 + 8 * smooth((u - .6) / .4) * Number(n < 5), -20, back); const tap = p < .86 ? hump(u, 0, .6) : 0; return { b: { x, y: -37 + tap * 3 }, m: { y: tap * 1.2, sy: 1 - tap * .025 } } } },
  stack: { every: 1.7, f: (p: number): Pose => { const fall = clamp((p - .15) / .25) ** 2, land = hump(p, .38, .62), eat = smooth((p - .62) / .25); return { b: { x: 0, y: lerp(-44, -33, fall) + land * 3 + eat * 13, s: smooth(p / .15) * (1 - eat), z: eat > 0 ? -1 : 1 }, m: { sx: 1 + land * .08, sy: 1 - land * .1 + hump(p, .7, .95) * .05 } } } },
  scan: { every: 4.2, f: (p: number): Pose => { const k = smooth(p / .16) * (1 - smooth((p - .84) / .16)), w = sin((p - .2) / .6 * TAU) * hump(p, .16, .84); return { look: [w * .9, .15 * k - .4 * (1 - k)], b: { x: 9, y: -44, lens: k }, m: { rot: w * 3 } } } }, // the ring becomes a monocle
  orbit: { every: 2.8, f: (p: number): Pose => ({ b: { x: cos(p * TAU) * 41, y: 2 + sin(p * TAU) * 13 - cos(p * TAU) * 9, z: sin(p * TAU), s: 1 + sin(p * TAU) * .2 }, m: { rot: cos(p * TAU) * 4 } }) },
  scribble: { every: 2.4, f: (p: number): Pose => { const w = p < .8 ? 1 : 0, k = p < .8 ? p / .8 : 1 - smooth((p - .8) / .2); return { b: { x: lerp(-22, 26, k), y: 32 + sin(p * TAU * 7) * 3.5 * w - (1 - w) * hump(p, .8, 1) * 6, rot: 28 + sin(p * TAU * 7) * 9 * w }, m: { rot: lerp(-3, 4, k), y: -2 } } } },
  bounce: { every: .92, f: (p: number): Pose => { const hit = hump(p, -.14, .14) + hump(p, .86, 1.14); return { b: { x: 0, y: -33 - 12 * (1 - (2 * p - 1) ** 2), sy: 1 - hit * .25, sx: 1 + hit * .2 }, m: { sy: 1 - hit * .07, sx: 1 + hit * .05 } } } },
  swing: { every: 1.6, f: (p: number): Pose => { const a = sin(p * TAU) * .75; return { b: { x: sin(a) * 40, y: 4 - cos(a) * 42, rot: a * 57 }, m: { rot: -a * 7 } } } },
  snip: { every: 1.5, f: (p: number): Pose => { const c = hump(p, .05, .3) + hump(p, .35, .6); return { b: { x: 4 + smooth((p - .6) / .3) * 8 - smooth((p - .9) / .1) * 8, y: -44 + c * 10 }, m: { sy: 1 - c * .05, sx: 1 + c * .04, rot: c * 2 } } } },
  ping: { every: 1.9, f: (p: number): Pose => { const k = 1 - (1 - p) ** 2; return { b: { x: 26, y: -26, s: .35 + k * 1.35, o: 1 - smooth((p - .45) / .55) }, m: { sx: 1 + hump(p, 0, .3) * .05, sy: 1 + hump(p, 0, .3) * .05 } } } },
  sort: { every: 2.4, f: (p: number): Pose => { const k = smooth(p / .22) - smooth((p - .5) / .22), a = lerp(Math.PI * 1.13, Math.PI * 1.87, k); return { b: { x: cos(a) * 39, y: 6 + sin(a) * 42 }, m: { rot: lerp(-5, 5, k), x: lerp(-1.5, 1.5, k) } } } },
  grow: { every: 3.2, f: (p: number): Pose => { const g = smooth(p / .45) * (1 - smooth((p - .88) / .12)), w = sin(p * TAU * 3) * hump(p, .35, .95); return { b: { x: 5 * g + w, y: -26 - 9 * g, s: .25 + g * 1.05, rot: w * 12, z: -1 }, m: { sy: 1 + g * .04, sx: 1 - g * .025, rot: w * 1.5 } } } },
  climb: { every: 2.6, f: (p: number): Pose => { const n = Math.min(3, Math.floor(p * 4.6)), u = clamp(p * 4.6 - n), k = (n + smooth(u / .6)) / 4, back = smooth((p - .9) / .1), h = lerp(k, 0, back); return { b: { x: lerp(38, 22, h), y: lerp(24, -36, h) - hump(u, 0, .6) * 5 * (1 - back) }, m: { sy: 1 + h * .07, sx: 1 - h * .04 } } } },
  stamp: { every: 1.6, f: (p: number): Pose => { const up = smooth(p / .4), hit = clamp((p - .45) / .1) ** 2, k = up * (1 - hit), thud = hump(p, .52, .8); return { b: { x: 25, y: 28 - k * 20, rot: k * -14, sx: 1 + thud * .2, sy: 1 - thud * .2 }, m: { y: thud * 1.5 - k, sy: 1 - thud * .05, sx: 1 + thud * .04 } } } },
  turn: { every: 2.4, f: (p: number): Pose => { const n = Math.min(3, Math.floor(p * 4)), k = smooth((p * 4 - n) / .45), at = [[-1, -1], [1, -1], [1, 1], [-1, 1], [-1, -1]], nudge = hump(p * 4 - n, 0, .5); return { b: { x: lerp(at[n][0], at[n + 1][0], k) * 9, y: -41 + lerp(at[n][1], at[n + 1][1], k) * 5 }, m: { rot: nudge * 5 * (n % 2 ? -1 : 1) } } } }, // draws a square
  toss: { every: 1.9, f: (p: number): Pose => { const k = p < .5 ? p * 2 : 2 - p * 2, catchL = hump(p, -.12, .12) + hump(p, .88, 1.12), catchR = hump(p, .38, .62); return { b: { x: lerp(-36, 36, k), y: 4 - 44 * (1 - (2 * k - 1) ** 2), rot: p * 720 }, m: { rot: catchR * 7 - catchL * 7, sy: 1 - (catchL + catchR) * .04 } } } },
  peek: { every: 3.6, f: (p: number): Pose => { const n = Math.floor(p * 3), u = p * 3 - n, out = smooth(u / .25) * (1 - smooth((u - .7) / .25)), [dx, dy] = [[36, -14], [-35, -18], [4, -39]][Math.min(n, 2)] as Point; return { b: { x: dx * lerp(.45, 1, out), y: dy * lerp(.45, 1, out), z: -1 }, m: { rot: dx * .1 * out } } } },
}
export type VerbId = keyof typeof VERBS
export const verbIds = Object.keys(VERBS) as VerbId[]

// ---------- the cast: [name, job, body, bit, verb, colour]
type Family = 'build' | 'look' | 'words' | 'show' | 'reach' | 'help'
type Member = Character & { name: string; job: string; family: Family }
const row = (family: Family, rows: [string, string, string, BodyId, TipId, VerbId, ColourId][]): Record<string, Member> => Object.fromEntries(rows.map(([id, name, job, body, bit, verb, colour]) => [id, { id, name, job, family, body, bit, verb, colour }]))
export const CAST: Record<string, Member> = {
  ...row('build', [['coder', 'Byte', 'Coding partner', 'block', 'dot', 'type', 'iris'], ['backend-engineer', 'Lin', 'Backend engineer', 'slab', 'dot', 'stack', 'teal'], ['frontend-engineer', 'Pixel', 'Frontend engineer', 'step', 'dot', 'turn', 'coral'], ['tech-lead', 'Ada', 'Tech lead', 'trap', 'dot', 'sort', 'butter'], ['qa-engineer', 'Rigel', 'Quality and release', 'tower', 'dot', 'stamp', 'lime'], ['technical-seo', 'Atlas', 'Technical SEO', 'house', 'ring', 'scan', 'sky']]),
  ...row('look', [['researcher', 'Scout', 'Researcher', 'slant', 'dot', 'orbit', 'tangerine'], ['analyst', 'Lens', 'Data analyst', 'hex', 'ring', 'scan', 'mint'], ['keyword-researcher', 'Query', 'Keyword researcher', 'pent', 'dot', 'toss', 'rose'], ['competitive-researcher', 'Watcher', 'Competitor research', 'dome', 'dot', 'peek', 'iris'], ['strategy-analyst', 'Prism', 'Strategy analyst', 'peak', 'dot', 'turn', 'orchid'], ['checker', 'Proof', 'Fact and quality check', 'gem', 'ring', 'scan', 'teal']]),
  ...row('words', [['writer', 'Echo', 'Writing and ideas', 'ribbon', 'dot', 'scribble', 'sky'], ['editor', 'Quill', 'Editor', 'leaf', 'dot', 'snip', 'coral'], ['humanizer', 'Voice', 'Tone and phrasing', 'bubble', 'dot', 'swing', 'orchid'], ['followup-writer', 'Nudge', 'Follow-ups', 'tag', 'dot', 'bounce', 'lime'], ['meeting-notes', 'Note', 'Meeting notes', 'page', 'dot', 'scribble', 'butter']]),
  ...row('show', [['motion-designer', 'Motion', 'Motion and brand', 'spark', 'dot', 'orbit', 'rose'], ['clip-editor', 'Cut', 'Video editor', 'play', 'dot', 'snip', 'tangerine'], ['video-producer', 'Reel', 'Video producer', 'star', 'dot', 'toss', 'butter'], ['design-critic', 'Frame', 'Design review', 'shield', 'dot', 'turn', 'iris']]),
  ...row('reach', [['growth-lead', 'Maya', 'Growth strategy', 'clover', 'dot', 'climb', 'mint'], ['seo-strategist', 'Nova', 'SEO strategy', 'burst', 'dot', 'climb', 'tangerine'], ['social', 'Orbit', 'Content distribution', 'flower', 'dot', 'orbit', 'orchid'], ['community', 'Pulse', 'Community', 'cloud', 'ring', 'ping', 'sky'], ['call-coach', 'Coach', 'Sales call coach', 'heart', 'dot', 'swing', 'rose']]),
  ...row('help', [['assistant', 'Milo', 'General assistant', 'toast', 'dot', 'bounce', 'coral'], ['operations', 'Ops', 'Operations', 'plus', 'dot', 'sort', 'stone'], ['inbox', 'Keeper', 'Email and leads', 'arch', 'dot', 'sort', 'sky'], ['plant-care', 'Fern', 'Plant care', 'pot', 'leaf', 'grow', 'lime'], ['study', 'Sage', 'Study partner', 'cushion', 'dot', 'climb', 'iris'], ['travel', 'Roam', 'Travel planner', 'capsule', 'dot', 'orbit', 'teal']]),
}
export const FAMILIES: Record<Family, string> = { build: 'Squares', look: 'Facets', words: 'Paper', show: 'Points', reach: 'Petals', help: 'Soft and sturdy' }
const familyBodies = (f: Family) => [...new Set(Object.values(CAST).filter(c => c.family === f).map(c => c.body))]

// ---------- making a new bot from its job title
const RULES: [RegExp, Family, TipId, VerbId][] = [
  [/plant|garden|植物/i, 'help', 'leaf', 'grow'], [/travel|trip|旅行/i, 'help', 'dot', 'orbit'], [/teach|tutor|study|learn|学习/i, 'help', 'dot', 'climb'], [/mail|inbox|邮件/i, 'help', 'dot', 'sort'],
  [/financ|account|invoice|budget|bookkeep|tax|财务/i, 'help', 'dot', 'stamp'], [/legal|law|contract|complian|法/i, 'show', 'dot', 'stamp'], [/recruit|hiring|talent|people|hr\b|招聘/i, 'look', 'dot', 'peek'],
  [/test|qa|quality|质量/i, 'build', 'dot', 'stamp'], [/secur|安全/i, 'show', 'ring', 'scan'], [/data|analy|metric|数据|分析/i, 'look', 'ring', 'scan'], [/research|find|scout|研究/i, 'look', 'dot', 'orbit'],
  [/devops|backend|infra|server|后端/i, 'build', 'dot', 'stack'], [/code|engineer|develop|program|编程|工程/i, 'build', 'dot', 'type'], [/video|film|clip|视频|剪辑/i, 'show', 'dot', 'snip'], [/design|brand|art|设计/i, 'show', 'dot', 'turn'],
  [/edit|proof|编辑/i, 'words', 'dot', 'snip'], [/writ|copy|content|note|写|文案/i, 'words', 'dot', 'scribble'], [/translat|language|翻译/i, 'words', 'dot', 'toss'], [/sales|coach|销售/i, 'reach', 'dot', 'swing'],
  [/support|community|customer|社区|客服/i, 'reach', 'ring', 'ping'], [/market|growth|seo|增长/i, 'reach', 'dot', 'climb'], [/schedul|calendar|plan|operat|运营/i, 'help', 'dot', 'sort'],
]
const hash = (s: string) => { let h = 2166136261; for (const c of s) h = Math.imul(h ^ c.codePointAt(0)!, 16777619); h ^= h >>> 15; h = Math.imul(h, 2246822507); return (h ^ h >>> 13) >>> 0 }
const pick = <T,>(list: T[], n: number) => list[n % list.length]
export const TEAM_COLOURS = (Object.keys(COLOURS) as ColourId[]).filter(colour => colour !== 'amethyst')
/** The job sets family, bit and verb; the id sets body and colour. */
export function makeBot(job: string, id = job): Character {
  const [, family, bit, verb] = RULES.find(([re]) => re.test(job)) ?? [0, 'help', 'dot', 'bounce'] as const, h = hash(id)
  return { id, bit, verb, body: pick(familyBodies(family), h), colour: pick(TEAM_COLOURS, h >>> 8) }
}
/** Fits the existing Bot.avatarId string, e.g. "bit:block.dot.type.iris". */
export const encode = (b: Look) => `bit:${b.body}.${b.bit}.${b.verb}.${b.colour}`
export function decode(value: unknown): Look | undefined {
  if (typeof value !== 'string' || !value.startsWith('bit:')) return
  const [body, bit, verb, colour, extra] = value.slice(4).split('.')
  if (extra !== undefined || !Object.hasOwn(BODIES, body) || !Object.hasOwn(BITS, bit) || !Object.hasOwn(VERBS, verb) || !Object.hasOwn(COLOURS, colour)) return
  return { body, bit, verb, colour } as Look
}

// ---------- states: the story is always "what is the bot doing with its bit?"
export const STATES: BotState[] = ['idle', 'thinking', 'working', 'waiting', 'blocked', 'done']
export const RUN_STATE: Record<string, BotState> = { queued: 'thinking', preparing: 'thinking', submitting: 'thinking', admitted: 'thinking', running: 'working', waiting_input: 'waiting', blocked: 'blocked', failed: 'blocked', unknown: 'blocked', completed: 'done', cancelled: 'idle' }
const noise = (seed: string, n: number) => hash(seed + ':' + n) / 2 ** 32
const HOME = { x: 31, y: -27 }
const POSE: Record<BotState, (t: number, c: Character) => Pose> = {
  idle(t, c) { // rests beside its bit; looks around at irregular moments, never on a loop
    const beat = 2.7, n = Math.floor(t / beat), u = (t / beat - n) * beat
    const spot = (k: number): Point => { const r = noise(c.id, k); return r < .4 ? [0, 0] : r < .62 ? [.75, -.7] : [noise(c.id, k + .1) * 1.8 - .9, noise(c.id, k + .2) * 1.2 - .6] }
    const a = spot(n - 1), b = spot(n), k = smooth(u / .32), look: Point = [lerp(a[0], b[0], k), lerp(a[1], b[1], k)]
    return { look, b: { ...HOME, y: HOME.y + sin(t * 1.5) * 1.4 }, m: { sy: 1 + sin(t * 1.9) * .008 } }
  },
  thinking(t) { const a = t * 1.9; return { follow: .85, b: { x: cos(a) * 17, y: -38 + sin(a) * 5, s: .85 + sin(a) * .12, z: sin(a) + .4 }, m: { rot: cos(a) * 3.5 } } },
  working(t, c) { const v: Verb = VERBS[c.verb], r = v.f((t / v.every) % 1); return { follow: .8, ...r } },
  waiting(t) { // holds the bit out to you
    const p = (t / 1.9) % 1, hop = hump(p, .08, .34), land = hump(p, .3, .5)
    return { wide: 1, look: [-.05, -.1], b: { x: 29, y: 24 - hop * 9, s: 1.5 + hop * .25, z: 1 }, m: { x: -3, rot: 4, y: -2 - hop * 5, sy: 1 + hop * .05 - land * .06, sx: 1 - hop * .03 + land * .05 } }
  },
  blocked(t) { return { look: [.6, .8], b: { x: 35, y: 34, rot: 70, o: .55 }, m: { y: 3, rot: 6 + sin(t * 1.3) * 1.2, sy: .93, sx: 1.04 } } },
  done(t) { // toss, catch, content
    const p = clamp(t / .95), hop = hump(p, .15, .75), squash = hump(p, 0, .24) + hump(p, .7, 1)
    return { look: [0, 0], b: { x: lerp(0, HOME.x, smooth((p - .5) / .5)), y: lerp(-32, HOME.y, p) - hop * 7, rot: p * 360, s: 1 + hop * .3 }, m: { y: -hop * 3, sy: 1 - squash * .1 + hop * .06, sx: 1 + squash * .08 - hop * .04 } }
  },
}
const REST: Record<BotState, number> = { idle: 0, thinking: 2.2, working: .55, waiting: .32, blocked: 0, done: 3 }
const full = (p: Pose) => {
  const b: BitPose = { x: 0, y: 0, s: 1, sx: 1, sy: 1, rot: 0, o: 1, z: 1, lens: 0, ...p.b }, m: BodyPose = { x: 0, y: 0, rot: 0, sx: 1, sy: 1, ...p.m }
  const follow = p.follow ?? 0, look: Point = p.look ?? [clamp(b.x / 34, -1, 1) * follow, clamp((b.y - 4) / 34, -1, 1) * follow]
  return { b, m, look, wide: p.wide ?? 0 }
}
const mix = <T extends BitPose | BodyPose>(a: T, b: T, k: number) => Object.fromEntries(Object.entries<number>(a).map(([q, v]) => [q, lerp(v, b[q as keyof T] as number, k)])) as T

// ---------- the antenna: the bit is its tip. Verbs were staged beside the body; this restages them above it.
const REACH = .68
function reach(b: BitPose, state: BotState, bot: Look, top: number) {
  const lift = top + 27, q = { ...b }
  if (b.lens === 1) return q
  if (state === 'idle') { q.x = 9 + b.x - HOME.x; q.y = top - 17 + b.y - HOME.y }
  else if (state === 'blocked') { q.x = 33; q.y = 6; q.o = 1; q.rot = 40 } // limp
  else if (state === 'waiting') { const wave = (24 - b.y) / 9; q.x = -4 + wave * 20; q.y = top - 21 - wave * 2; q.rot = -8 + wave * 24 } // hand up
  else if (state === 'done') { q.x = b.x * .3; q.y = b.y + lift - 14 }
  else if (state === 'thinking') q.y += lift - 6
  else if (bot.verb === 'orbit') { q.x = b.x * .6; q.y = top - 15 + b.z * 6; q.z = 1 }
  else if (bot.verb === 'scribble') { q.x = b.x * .8; q.y = b.y - 76 + lift }
  else if (bot.verb === 'stamp') { const up = (28 - b.y) / 20; q.x = 3 + up * 5; q.y = top - 5 - up * 14 }
  else if (bot.verb === 'ping') { q.x = b.x - 21; q.y = b.y - 19 + lift }
  else if (b.y < -24) q.y += lift - 5
  // A short antenna: every gesture keeps its shape at a smaller reach.
  q.x *= REACH; q.y = top + (q.y - top) * REACH
  return q
}

const f1 = (n: number) => Math.round(n * 100) / 100
function outline(r: number[], size: number) {
  const p = r.map((v, i) => [v * size * cos(i / N * TAU), v * size * sin(i / N * TAU)]); let d = `M${f1(p[0][0])} ${f1(p[0][1])}`
  for (let i = 0; i < N; i++) { const a = p[(i + N - 1) % N], b = p[i], c = p[(i + 1) % N], e = p[(i + 2) % N]; d += `C${f1(b[0] + (c[0] - a[0]) / 6)} ${f1(b[1] + (c[1] - a[1]) / 6)} ${f1(c[0] - (e[0] - b[0]) / 6)} ${f1(c[1] - (e[1] - b[1]) / 6)} ${f1(c[0])} ${f1(c[1])}` }
  return d + 'Z'
}
const cache = new Map<string, string>()
const once = (k: string, f: () => string) => { let d = cache.get(k); if (d === undefined) cache.set(k, d = f()); return d }
const tint = (a: string, b: string, k: number) => '#' + [1, 3, 5].map(i => Math.round(lerp(parseInt(a.slice(i, i + 2), 16), parseInt(b.slice(i, i + 2), 16), k)).toString(16).padStart(2, '0')).join('')
const BLEND = .35
// Lids: how far each covers the eye (share of its height), the upper lid's slant, and how far the cheek arches up.
// With one eye, a lone curved line reads as a mouth, so every mood keeps the round socket visible.
type Lids = [upper: number, lower: number, slant: number, cheek: number]
const LIDS: Record<string, Lids> = { open: [.04, 0, 0, 0], wide: [0, 0, 0, 0], sad: [.36, 0, -.26, 0], focus: [.1, .1, 0, 0], up: [0, .06, 0, 0], happy: [0, .4, 0, .75] }

// ---------- morphing: a shape is numbers all the way down, so one can turn into another at any moment
/** Everything about a body that changes when a bot takes another shape or colour. `key` names a finished one, for caching. */
export type Shape = { key?: string; r: number[]; fit: Point; room: number; fill: string; deep: string }
const shapes = new Map<string, Shape>()
export function shapeOf({ body, colour }: Look): Shape {
  const key = body + '.' + colour
  let shape = shapes.get(key)
  if (!shape) {
    const r = BODIES[body], fit = FIT[body] ?? [0, 3], [fill, deep] = COLOURS[colour]
    shapes.set(key, shape = { key, r, fit, room: roomAt(r, fit[0], fit[1]), fill, deep })
  }
  return shape
}
const MORPH = .7
/** Springs a little past the target before it settles. */
const spring = (k: number) => { const q = clamp(k) - 1; return 1 + 2.3 * q ** 3 + 1.3 * q ** 2 }
/** The change pours from the antenna down, so the outline flows instead of scaling. */
export function morph(a: Shape, b: Shape, p: number): Shape {
  if (p >= 1) return b
  const k = smooth(p)
  return {
    r: b.r.map((v, i) => lerp(a.r[i], v, spring((p * 1.35 - .35 * (1 + sin(i / N * TAU)) / 2)))),
    fit: [lerp(a.fit[0], b.fit[0], k), lerp(a.fit[1], b.fit[1], k)], room: lerp(a.room, b.room, k),
    fill: tint(a.fill, b.fill, k), deep: tint(a.deep, b.deep, k),
  }
}

/**
 * One frame, as layers to draw in order: { d, transform, fill, stroke, width, opacity }.
 * The colour 'bit' is the antenna's, so a theme can recolour it. No clips, masks or gradients.
 * clock: { state, since, from, fromSince } in seconds.
 */
export function sample(bot: Character, t: number, clock: Clock, { compact = false, still = false, shape = shapeOf(bot) }: { compact?: boolean; still?: boolean; shape?: Shape } = {}) {
  const top = -shape.r[N * 3 / 4] * 27.5
  const at = (s: BotState, since: number, who = bot) => { const p = full(POSE[s](still ? REST[s] : Math.max(0, t - since), who)); return { ...p, b: reach(p.b, s, who, top), lids: LIDS[eyes(s, who)] } }
  let pose = at(clock.state, clock.since), swap = 1
  if (!still && clock.from) {
    swap = clamp((t - clock.since) / BLEND)
    if (swap < 1) { const old = at(clock.from, clock.fromSince ?? 0, clock.fromBot), k = smooth(swap), late = swap < .4; pose = { b: mix(old.b, pose.b, k), m: mix(old.m, pose.m, k), look: [lerp(old.look[0], pose.look[0], k), lerp(old.look[1], pose.look[1], k)], lids: late ? old.lids : pose.lids, wide: late ? old.wide : pose.wide } }
  }
  // Blinks: seeded per bot so a roster never blinks in unison. A state change hides its eye swap in one.
  let lid = swap < 1 ? hump(swap, 0, .8) : 0
  if (!still) { const n = Math.floor(t / 3.3), when = .4 + noise(bot.id + 'b', n) * 2.3, u = t - n * 3.3 - when; lid = Math.max(lid, hump(u, 0, .22), noise(bot.id + 'd', n) > .78 ? hump(u, .27, .47) : 0) }
  const { b, m, look } = pose, { fit: [fx, fy], room, fill, deep } = shape

  const rot = m.rot + look[0] * 4, lean = rot * Math.PI / 180, bx = m.x + look[0] * 1.2, by = 4 + m.y + 29 * (1 - m.sy)
  const onBody = `translate(${f1(bx)} ${f1(by)}) rotate(${f1(rot)}) scale(${f1(m.sx)} ${f1(m.sy)})`
  const place = (x: number, y: number) => [bx + x * m.sx * cos(lean) - y * m.sy * sin(lean), by + x * m.sx * sin(lean) + y * m.sy * cos(lean)]

  // The eye rides a sphere: it slides towards the look and narrows near the rim.
  const R = Math.min(16, room * .78) * (compact ? 1.1 : 1) * (1 + b.lens * .16) * (pose.wide ? 1.1 : 1), slide = Math.min(7.5, Math.max(2.5, room - R + 1)), ex = fx + look[0] * slide, ey = fy + look[1] * slide * .75, rx = R * (1 - .2 * Math.abs(look[0]))
  const [upper, lower, slant, cheek] = pose.lids, hi = lerp(-R * 1.25 + upper * 2 * R, R * .3, lid), lo = lerp(R - lower * 2 * R, R * .3, lid)
  const inLids = (x: number, y: number) => { const q = (x / rx) ** 2, floor = lo + cheek * R * q * (1 - lid), roof = hi + slant * x * (1 - lid) + R * .25 * q; return [x, clamp(y, Math.min(floor, roof), floor)] }
  const disc = (cx: number, cy: number, w: number, h: number, n: number) => { let d = ''; for (let i = 0; i < n; i++) { const a = i / n * TAU, [x, y] = inLids(cx + cos(a) * w, cy + sin(a) * h); d += `${i ? 'L' : 'M'}${f1(ex + x)} ${f1(ey + y)}` } return d + 'Z' }
  const pr = R * (.66), slack = R - pr - 1, px = clamp(look[0], -1, 1) * slack * .92, py = clamp(look[1], -1, 1) * slack, gone = lid > .9
  const line = `M${f1(ex - rx * .8)} ${f1(ey + R * .34)}Q${f1(ex)} ${f1(ey + R * .42)} ${f1(ex + rx * .8)} ${f1(ey + R * .34)}`, socket = tint(fill, deep, .2)

  // A lens has to be see-through, whatever the antenna carries otherwise.
  const tip: TipId = b.lens ? 'ring' : bot.bit
  let tipSize = (compact ? 7.6 : 5.4) * b.s
  if (b.lens) { const [x, y] = place(ex, ey); b.x = lerp(b.x, x, b.lens); b.y = lerp(b.y, y, b.lens); tipSize = lerp(tipSize, R * 1.2, b.lens) }
  const [x0, y0] = place(0, top), dx = b.x - x0, over = Math.max(0, b.y - y0 + 8), cx = x0 + sin(lean) * 12 + dx * (over ? .75 : .12), cy = y0 - 9 - over * .42 - Math.abs(dx) * .12
  const tx = b.x - cx, ty = b.y - cy, trim = tip === 'ring' ? tipSize / Math.hypot(tx, ty) : 0
  const ring = tip === 'ring', stroke = Math.min(.46, 3 / tipSize)
  const arm: Layer[] = [
    { d: `M${f1(x0)} ${f1(y0)}Q${f1(cx)} ${f1(cy)} ${f1(b.x - tx * trim)} ${f1(b.y - ty * trim)}`, fill: 'none', stroke: 'bit', width: compact ? 3.8 : 2.8 },
    { d: once('i' + tip, () => outline(BITS[tip], 1)), transform: `translate(${f1(b.x)} ${f1(b.y)}) rotate(${f1(b.rot)}) scale(${f1(Math.max(.01, tipSize * b.sx))} ${f1(Math.max(.01, tipSize * b.sy))})`, fill: ring ? 'none' : 'bit', stroke: ring ? 'bit' : 'none', width: f1(compact ? .5 : stroke), opacity: f1(b.o) },
  ]
  // Shade: the lit part is the body with its lower right edge pulled in. The light stays put while the body leans.
  const r = shape.r, light = 1.12 - lean - look[0] * .5
  const lit = outline(r.map((v, i) => v - .2 * Math.max(0, cos(i / N * TAU - light)) ** 1.6), 29)
  const body: Layer[] = [
    { d: shape.key ? once('b' + shape.key, () => outline(r, 29)) : outline(r, 29), transform: onBody, fill: socket },
    { d: lit, transform: onBody, fill },
    { d: `M${f1(ex - rx)} ${f1(ey)}a${f1(rx)} ${f1(R)} 0 1 0 ${f1(rx * 2)} 0a${f1(rx)} ${f1(R)} 0 1 0 ${f1(-rx * 2)} 0Z`, transform: onBody, fill: socket },
    { d: gone ? '' : disc(0, 0, rx, R, 40), transform: onBody, fill: '#ffffff' },
    { d: gone ? '' : disc(px, py, pr * (1 - .2 * Math.abs(look[0])), pr, 28), transform: onBody, fill: deep },
    { d: gone || compact || lid > .3 ? '' : disc(px - pr * .32, py - pr * .36, pr * .3, pr * .3, 14) + disc(px + pr * .38, py + pr * .36, pr * .15, pr * .15, 10), transform: onBody, fill: '#ffffff' },
    { d: lid > .8 ? line : '', transform: onBody, fill: 'none', stroke: deep, width: 3.2 },
  ]
  return { layers: b.z < 0 ? [...arm, ...body] : [...body, ...arm], bit: deep, body: fill }
}
const eyes = (state: BotState, bot: Look) => ({ idle: 'open', thinking: 'up', working: bot.verb === 'scan' ? 'open' : 'focus', waiting: 'wide', blocked: 'sad', done: 'happy' })[state]

export const VIEW = '-48 -55 96 96', LAYERS = 9
/** The antenna needs a lighter tone on dark pages. */
export const tipColour = (deep: string, body: string, dark: boolean) => dark ? tint(body, '#ffffff', .6) : deep

// ---------- one bot on one screen: its state, its shape and what it is turning into
const HOLD = 2.8
/** What a shape-shifter becomes while it works: one clear silhouette from each kind of specialist. */
const TOUR: BodyId[] = ['hex', 'bubble', 'star', 'clover', 'house', 'heart', 'shield', 'cloud']
export class Actor {
  private clock: Clock
  private from: Shape
  private to: Character
  private turned = -Infinity
  private asked: BotState
  bot: Character
  /** Takes the specialists' shapes while working, and its own again afterwards. */
  shifts: boolean
  constructor(bot: Character, state: BotState, shifts = false) {
    this.bot = this.to = bot
    this.shifts = shifts
    this.asked = state
    this.from = shapeOf(bot)
    // "done" celebrates a change; a bot that finished earlier is simply at rest.
    this.clock = { state: state === 'done' ? 'idle' : state, since: 0 }
  }
  begin(t: number) { this.clock.since = t }
  set(state: BotState, t: number) {
    if (state !== this.asked) { this.asked = state; this.turn(state, t) }
  }
  private turn(state: BotState, t: number) {
    if (state !== this.clock.state) this.clock = { state, since: t, from: this.clock.state, fromSince: this.clock.since, fromBot: this.to }
  }
  private shape(t: number) { return morph(this.from, shapeOf(this.to), (t - this.turned) / MORPH) }
  /** Starts from the outline on screen, so an interrupted morph never jumps. */
  private become(next: Character, t: number) {
    if (next.body !== this.to.body || next.colour !== this.to.colour) { this.from = this.shape(t); this.turned = t }
    // A new activity eases out of the old one.
    if (next.verb !== this.to.verb && this.clock.state === 'working' && this.clock.since < t) this.clock = { state: 'working', since: t, from: 'working', fromSince: this.clock.since, fromBot: this.to }
    this.to = next
  }
  frame(t: number, { compact = false, still = false } = {}) {
    if (still) {
      this.to = this.bot; this.turned = -Infinity
      return sample(this.bot, t, this.clock.state === 'done' ? { state: 'idle', since: t } : this.clock, { compact, still })
    }
    if (this.clock.state === 'done' && t - this.clock.since > 2.6) this.turn('idle', t)
    const step = this.shifts && this.clock.state === 'working' ? Math.floor((t - this.clock.since) / HOLD) : 0
    this.become(step > 0 ? { ...this.bot, body: pick(TOUR.filter(body => body !== this.bot.body), step - 1) } : this.bot, t)
    return sample(this.to, t, this.clock, { compact, shape: this.shape(t) })
  }
}
export const FRAME = 1 / 31
