import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { Pressable, StyleSheet, Switch, Text, View, type StyleProp, type ViewStyle } from 'react-native'
import Svg, { Path } from 'react-native-svg'
import { File, Paths } from 'expo-file-system'
import { Actor, COLOURS, FRAME, STATES, VIEW, encode, tipColour, type BotState, type Character } from '../../frontend/src/bots/bits'
import { CHIEF, bodyIds, bodyNames, botLook, colourIds, colourNames, readChief, stateNames, writeChief, type Chief } from '../../frontend/src/bots/looks'
import { useLocale } from './locale'
import { dark } from './theme'
import { ink, line, muted, useReducedMotion } from './ui'

const preference = new File(Paths.document, 'chief.txt')
const Context = createContext<Chief & { save: (next: Chief) => void }>({ ...readChief(null), save: () => {} })
export function ChiefProvider({ children }: { children: ReactNode }) {
  const [chief, setChief] = useState<Chief>()
  useEffect(() => { preference.text().then(readChief, () => readChief(null)).then(setChief) }, [])
  function save(next: Chief) {
    setChief(next)
    try {
      if (!preference.exists) preference.create()
      preference.write(writeChief(next))
    } catch { /* Keep the choice in memory if local storage is unavailable. */ }
  }
  return chief && <Context.Provider value={{ ...chief, save }}>{children}</Context.Provider>
}
export const useChief = () => useContext(Context)

const now = () => performance.now() / 1000
type BitProps = { look: Character; state?: BotState; size?: number; still?: boolean; shifts?: boolean; accessibilityLabel?: string; testID?: string; style?: StyleProp<ViewStyle> }
/** One bot. A new look morphs into place; `still` draws a resting pose, for lists and history. */
export function Bit({ look, state = 'idle', size = 36, still = false, shifts = false, accessibilityLabel, testID, style }: BitProps) {
  const reduced = useReducedMotion(), resting = still || reduced
  const [, draw] = useState(0)
  const actor = useRef<Actor>(undefined)
  if (!actor.current) { actor.current = new Actor(look, state, shifts); actor.current.begin(now()) }
  const t = now()
  actor.current.bot = look; actor.current.shifts = shifts; actor.current.set(state, t)
  useEffect(() => {
    if (resting) return
    let last = 0, frame = requestAnimationFrame(function tick() {
      const at = now()
      if (at - last >= FRAME) { last = at; draw(at) }
      frame = requestAnimationFrame(tick)
    })
    return () => cancelAnimationFrame(frame)
  }, [resting])
  const { layers, bit, body } = actor.current.frame(t, { compact: size <= 30, still: resting })
  const paint = (value = 'none') => value === 'bit' ? tipColour(bit, body, dark) : value
  return <View accessible={!!accessibilityLabel} accessibilityLabel={accessibilityLabel} accessibilityRole={accessibilityLabel ? 'image' : undefined} testID={testID} style={[{ width: size, height: size }, style]}>
    <Svg width={size} height={size} viewBox={VIEW} style={{ overflow: 'visible' }}>
      {layers.map((layer, i) => <Path key={i} d={layer.d || 'M0 0'} transform={layer.transform} fill={paint(layer.fill)} stroke={paint(layer.stroke)} strokeWidth={layer.width ?? 0} strokeLinecap="round" opacity={layer.d ? layer.opacity ?? 1 : 0} />)}
    </Svg>
  </View>
}

/** The main bot, as the user set it up. It rests unless it is given something to do. */
export function ChiefBit({ state, still, ...props }: Omit<BitProps, 'look' | 'shifts'>) {
  const { look, shifts } = useChief()
  return <Bit {...props} look={look} shifts={shifts} state={state} still={still ?? !state} />
}
/** A team member. Without a bot it is the coordinator, who is the chief of staff. */
export function BotAvatar({ bot, state, size = 40 }: { bot?: Parameters<typeof botLook>[0]; state?: BotState; size?: number }) {
  return bot ? <Bit look={botLook(bot)} state={state} still={!state} size={size} /> : <ChiefBit state={state} size={size} />
}

/** Colour and shape, for any bot. `initial` is the look that Reset returns to. */
export function LookPicker({ look, initial, onChange }: { look: Character; initial: Character; onChange: (look: Character | undefined) => void }) {
  const { t } = useLocale()
  return <View style={{ gap: 10 }}>
    <View style={styles.heading}><Text style={styles.label}>{t('Color')}</Text>
      {encode(look) !== encode(initial) && <Pressable accessibilityRole="button" hitSlop={10} onPress={() => onChange(undefined)}><Text style={styles.reset}>{t('Reset to default')}</Text></Pressable>}</View>
    <View style={styles.colours}>
      {colourIds.map(colour => <Pressable key={colour} accessibilityRole="button" accessibilityLabel={t(colourNames[colour])} accessibilityState={{ selected: look.colour === colour }} onPress={() => onChange({ ...look, colour })}
        style={[styles.ring, look.colour === colour && { borderColor: ink }]}><View style={[styles.swatch, { backgroundColor: COLOURS[colour][0] }]} /></Pressable>)}
    </View>
    <View style={styles.heading}><Text style={styles.label}>{t('Shape')}</Text></View>
    <View style={styles.shapes}>
      {bodyIds.map(body => <Pressable key={body} accessibilityRole="button" accessibilityLabel={t(bodyNames[body])} accessibilityState={{ selected: look.body === body }} onPress={() => onChange({ ...look, body })}
        style={[styles.shape, look.body === body && { borderColor: ink }]}><Bit look={{ ...look, body }} size={46} still /></Pressable>)}
    </View>
  </View>
}

export function ChiefSettings() {
  const { t } = useLocale()
  const { look, shifts, save } = useChief()
  const [state, setState] = useState<BotState>('idle')
  return <View style={{ gap: 18, paddingBottom: 16 }}>
    <Text style={styles.hint}>{t('The main bot. It runs your chats and coordinates your teams.')} {t('Your choice is saved only on this device.')}</Text>
    <View style={styles.preview}>
      <Bit look={look} state={state} shifts={shifts} size={168} />
      <View style={styles.states}>{STATES.map(value => <Pressable key={value} accessibilityRole="button" accessibilityState={{ selected: state === value }} onPress={() => setState(value)}
        style={[styles.state, state === value && { borderColor: ink }]}><Text style={{ fontSize: 12, color: state === value ? ink : muted }}>{t(stateNames[value])}</Text></Pressable>)}</View>
    </View>
    <View style={styles.heading}><Text style={{ color: ink, fontSize: 15, flex: 1 }}>{t('Morph into other shapes while working')}</Text>
      <Switch accessibilityLabel={t('Morph into other shapes while working')} value={shifts} onValueChange={next => save({ look, shifts: next })} /></View>
    <LookPicker look={look} initial={CHIEF} onChange={next => save({ look: next ?? CHIEF, shifts })} />
  </View>
}

const styles = StyleSheet.create({
  heading: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: 28, gap: 12 },
  label: { fontSize: 13, color: muted },
  reset: { fontSize: 13, color: ink, textDecorationLine: 'underline' },
  hint: { color: muted, fontSize: 13, lineHeight: 20 },
  preview: { alignItems: 'center', padding: 16, borderRadius: 20, backgroundColor: '#f6f6f8', gap: 14 },
  states: { flexDirection: 'row', justifyContent: 'center', flexWrap: 'wrap', gap: 6 },
  state: { minHeight: 36, justifyContent: 'center', paddingHorizontal: 11, borderRadius: 10, borderWidth: 1, borderColor: line, backgroundColor: '#fff' },
  colours: { flexDirection: 'row', flexWrap: 'wrap', gap: 6 },
  ring: { width: 44, height: 44, borderRadius: 22, borderWidth: 2, borderColor: 'transparent', alignItems: 'center', justifyContent: 'center' },
  swatch: { width: 34, height: 34, borderRadius: 17 },
  shapes: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  shape: { width: 60, height: 60, borderRadius: 14, borderWidth: 2, borderColor: 'transparent', backgroundColor: '#f6f6f8', alignItems: 'center', justifyContent: 'center' },
})
