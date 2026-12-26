import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AppState, Pressable, ScrollView, StyleSheet, Switch, Text, TextInput, View, type StyleProp, type ViewStyle } from 'react-native'
import Svg, { Path } from 'react-native-svg'
import { File, Paths } from 'expo-file-system'
import { Actor, COLOURS, FRAME, STATES, VIEW, encode, tipColour, type BotState, type Character } from '../../frontend/src/bots/bits'
import { CHIEF, bodyIds, bodyNames, colourIds, colourNames, stateNames, surprise, tipIds, tipNames, verbIds, verbNames } from '../../frontend/src/bots/looks'
import { ChiefStoreContext, useChief } from '../../frontend/src/bots/chief'
import { ChiefStore } from '../../frontend/src/bots/chiefStore'
import { useLocale } from './locale'
import { dark } from './theme'
import { ink, line, muted, useReducedMotion } from './ui'

const preference = new File(Paths.document, 'chief.txt')
function keep(text: string) {
  try {
    if (!preference.exists) preference.create()
    preference.write(text)
  } catch { /* Keep the choice in memory if local storage is unavailable. */ }
}
export function ChiefProvider({ children }: { children: ReactNode }) {
  const [store, setStore] = useState<ChiefStore>()
  useEffect(() => { preference.text().then(text => text, () => null).then(saved => setStore(new ChiefStore(saved, keep))) }, [])
  return store && <ChiefStoreContext.Provider value={store}>{children}</ChiefStoreContext.Provider>
}
/** Reports each time the app comes back to the front. */
export function onAppShown(listener: () => void) {
  const shown = AppState.addEventListener('change', state => { if (state === 'active') listener() })
  return () => shown.remove()
}
export { useChief }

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

/** The main bot, as the user set it up. It rests unless it is given something to do.
 *  Only where `shifts` is given, in the main chat, may it take other shapes, if the user allows it. */
export function ChiefBit({ state, still, shifts = false, ...props }: Omit<BitProps, 'look'>) {
  const chief = useChief()
  return <Bit {...props} look={chief.look} shifts={shifts && chief.shifts} state={state} still={still ?? !state} />
}
type Choose = { look: Character; onChange: (look: Character) => void; centered?: boolean }
const middle = { justifyContent: 'center' } as const
export function Swatches({ look, onChange, centered }: Choose) {
  const { t } = useLocale()
  return <View style={[styles.colours, centered && middle]}>
    {colourIds.map(colour => <Pressable key={colour} accessibilityRole="button" accessibilityLabel={t(colourNames[colour])} accessibilityState={{ selected: look.colour === colour }} onPress={() => onChange({ ...look, colour })}
      style={[styles.ring, look.colour === colour && { borderColor: ink }]}><View style={[styles.swatch, { backgroundColor: COLOURS[colour][0] }]} /></Pressable>)}
  </View>
}
export function Shapes({ look, onChange, centered, bodies = bodyIds }: Choose & { bodies?: typeof bodyIds }) {
  const { t } = useLocale()
  return <View style={[styles.shapes, centered && middle]}>
    {bodies.map(body => <Pressable key={body} accessibilityRole="button" accessibilityLabel={t(bodyNames[body])} accessibilityState={{ selected: look.body === body }} onPress={() => onChange({ ...look, body })}
      style={[styles.shape, look.body === body && { borderColor: ink }]}><Bit look={{ ...look, body }} size={46} still /></Pressable>)}
  </View>
}
function Chips<Id extends string>({ ids, names, value, onChange, centered }: { ids: readonly Id[]; names: Record<Id, string>; value: Id; onChange: (id: Id) => void; centered?: boolean }) {
  const { t } = useLocale()
  return <View style={[styles.states, centered && middle]}>{ids.map(id => <Pressable key={id} accessibilityRole="button" accessibilityState={{ selected: value === id }} onPress={() => onChange(id)}
    style={[styles.state, value === id && { borderColor: ink }]}><Text style={{ fontSize: 13, color: value === id ? ink : muted }}>{t(names[id])}</Text></Pressable>)}</View>
}

/** Everything about a look, for any bot. `initial` is the look that Reset returns to. */
export function LookPicker({ look, initial, onChange, onMove }: { look: Character; initial: Character; onChange: (look: Character | undefined) => void; onMove?: () => void }) {
  const { t } = useLocale()
  return <View style={{ gap: 10 }}>
    <View style={styles.heading}><Pressable accessibilityRole="button" style={styles.state} onPress={() => onChange(surprise(look))}><Text style={{ color: ink, fontSize: 13 }}>{t('Surprise me')}</Text></Pressable>
      {encode(look) !== encode(initial) && <Pressable accessibilityRole="button" hitSlop={10} onPress={() => onChange(undefined)}><Text style={styles.reset}>{t('Reset to default')}</Text></Pressable>}</View>
    <Text style={styles.label}>{t('Color')}</Text><Swatches look={look} onChange={onChange} />
    <Text style={styles.label}>{t('Shape')}</Text><Shapes look={look} onChange={onChange} />
    <Text style={styles.label}>{t('Antenna')}</Text><Chips ids={tipIds} names={tipNames} value={look.bit} onChange={bit => onChange({ ...look, bit })} />
    <Text style={styles.label}>{t('Signature move')}</Text><Chips ids={verbIds} names={verbNames} value={look.verb} onChange={verb => { onChange({ ...look, verb }); onMove?.() }} />
  </View>
}

function NameField() {
  const { t } = useLocale()
  const { name, save } = useChief()
  const [draft, setDraft] = useState<string>(), typed = useRef<string>(undefined)
  typed.current = draft
  useEffect(() => () => { if (typed.current !== undefined) save({ name: typed.current }) }, [save])
  return <View style={{ gap: 10 }}><Text style={styles.label}>{t('Name')}</Text>
    <TextInput accessibilityLabel={t('Name')} value={draft ?? name} placeholder="Kami" placeholderTextColor={muted} maxLength={40} autoCapitalize="words" autoCorrect={false} returnKeyType="done"
      onChangeText={setDraft} onBlur={() => { if (typed.current !== undefined) save({ name: typed.current }); setDraft(undefined) }} style={styles.name} /></View>
}

/** The studio for the main bot. The stage stays in view above the choices. */
export function DesignKami({ onIntroduction }: { onIntroduction: () => void }) {
  const { t } = useLocale()
  const { look, shifts, called, save } = useChief()
  const [state, setState] = useState<BotState>('idle')
  return <View style={{ flexShrink: 1 }}>
    <View style={[styles.stage, { backgroundColor: COLOURS[look.colour][0] + '24' }]}>
      <Bit look={look} state={state} shifts={shifts && state === 'working'} size={150} />
      <Chips ids={STATES} names={stateNames} value={state} onChange={setState} centered />
    </View>
    <ScrollView keyboardShouldPersistTaps="handled" style={{ flexShrink: 1 }} contentContainerStyle={{ gap: 18, paddingTop: 20, paddingBottom: 32 }}>
      <Text style={styles.hint}>{t('The main bot. It runs your chats and gets your work done.')} {t('Its name and look are the same on all your devices.')}</Text>
      <NameField />
      <LookPicker look={look} initial={CHIEF} onMove={() => setState('working')} onChange={next => save({ look: next ?? CHIEF })} />
      <View style={styles.heading}><Text style={{ color: ink, fontSize: 15, flex: 1 }}>{t('Morph into other shapes while working')}</Text>
        <Switch accessibilityLabel={t('Morph into other shapes while working')} value={shifts} onValueChange={next => save({ shifts: next })} /></View>
      <Pressable accessibilityRole="button" hitSlop={10} onPress={onIntroduction}><Text style={styles.reset}>{t('Meet {name} again', { name: called })}</Text></Pressable>
    </ScrollView>
  </View>
}

const styles = StyleSheet.create({
  heading: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: 28, gap: 12 },
  label: { fontSize: 13, color: muted },
  reset: { fontSize: 13, color: ink, textDecorationLine: 'underline' },
  name: { minHeight: 46, paddingHorizontal: 14, borderWidth: 1, borderColor: line, borderRadius: 12, backgroundColor: '#fff', color: ink, fontSize: 16 },
  hint: { color: muted, fontSize: 13, lineHeight: 20 },
  stage: { alignItems: 'center', padding: 14, borderRadius: 24, gap: 12 },
  states: { flexDirection: 'row', flexWrap: 'wrap', gap: 6 },
  state: { minHeight: 36, justifyContent: 'center', paddingHorizontal: 11, borderRadius: 10, borderWidth: 1, borderColor: line, backgroundColor: '#fff' },
  colours: { flexDirection: 'row', flexWrap: 'wrap', gap: 6 },
  ring: { width: 44, height: 44, borderRadius: 22, borderWidth: 2, borderColor: 'transparent', alignItems: 'center', justifyContent: 'center' },
  swatch: { width: 34, height: 34, borderRadius: 17 },
  shapes: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  shape: { width: 60, height: 60, borderRadius: 14, borderWidth: 2, borderColor: 'transparent', backgroundColor: '#f6f6f8', alignItems: 'center', justifyContent: 'center' },
})
