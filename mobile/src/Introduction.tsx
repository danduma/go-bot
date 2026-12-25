import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AccessibilityInfo, Animated, Keyboard, KeyboardAvoidingView, Modal, Pressable, ScrollView, StyleSheet, Text, TextInput, useWindowDimensions, View, type StyleProp, type ViewStyle } from 'react-native'
import { X } from 'lucide-react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { CAST, COLOURS } from '../../frontend/src/bots/bits'
import { calledName, surprise, tidyName } from '../../frontend/src/bots/looks'
import { PAINT, crew, goals, mannerOf, manners, mannerText, starterShapes, steps } from '../../frontend/src/onboarding/steps'
import { Bit, Shapes, Swatches, useChief } from './Bit'
import { useLocale } from './locale'
import { IconButton, ink, muted, useReducedMotion } from './ui'

/** Bounces its content in after `delay` ms. */
function Pop({ delay = 0, style, children }: { delay?: number; style?: StyleProp<ViewStyle>; children: ReactNode }) {
  const reduced = useReducedMotion(), motion = useRef(new Animated.Value(0)).current
  useEffect(() => {
    if (reduced) { motion.setValue(1); return }
    const spring = Animated.spring(motion, { toValue: 1, delay, friction: 6, tension: 90, useNativeDriver: true })
    spring.start(); return () => spring.stop()
  }, [reduced])
  return <Animated.View style={[style, { opacity: motion, transform: [{ translateY: motion.interpolate({ inputRange: [0, 1], outputRange: [14, 0] }) }, { scale: motion.interpolate({ inputRange: [0, 1], outputRange: [.86, 1] }) }] }]}>{children}</Animated.View>
}

/** The first meeting with Kami. `close` gets the first request, if the user picked one. */
export function Introduction({ close }: { close: (prompt?: string) => void }) {
  const { t } = useLocale()
  const { look, shifts, name, personality, save } = useChief()
  const inset = useSafeAreaInsets(), reduced = useReducedMotion(), { height } = useWindowDimensions()
  const [index, setIndex] = useState(0), [goal, setGoal] = useState<typeof goals[number]>()
  const [draft, setDraft] = useState(name), called = calledName(tidyName(draft))
  const manner = mannerOf(personality, t), [own, setOwn] = useState('')
  // What the user wrote in Settings stays one of the choices.
  useEffect(() => { if (!manner) setOwn(personality) }, [manner, personality])
  // While the user types a name, Kami and its words shrink so that the greeting stays above the keyboard.
  const [typing, setTyping] = useState(false)
  useEffect(() => {
    const shown = Keyboard.addListener('keyboardDidShow', () => setTyping(true)), hidden = Keyboard.addListener('keyboardDidHide', () => setTyping(false))
    return () => { shown.remove(); hidden.remove() }
  }, [])
  const step = steps[index], last = index === steps.length - 1, size = typing ? 92 : height < 740 ? 150 : 200
  const progress = useRef(new Animated.Value(1 / steps.length)).current
  useEffect(() => {
    const value = (index + 1) / steps.length
    if (reduced) progress.setValue(value)
    else Animated.spring(progress, { toValue: value, friction: 7, useNativeDriver: false }).start()
    if (index) AccessibilityInfo.announceForAccessibility(t(step.title, { name: called }) + ' ' + t(step.text))
  }, [index, reduced])
  function go(to: number) { save({ name: draft }); setIndex(to) }
  function finish(prompt?: string) { save({ name: draft, introduced: true }); close(prompt) }
  const body = (item: typeof goals[number]) => item.id === 'chat' ? look.body : item.body
  const shown = last && goal ? { ...look, body: body(goal) } : { ...look, ...step.as }
  const blocked = last && !goal
  return <Modal visible animationType="fade" onRequestClose={() => index ? go(index - 1) : finish()}>
    <KeyboardAvoidingView behavior="padding" testID="introduction" style={{ flex: 1, backgroundColor: '#fff', paddingTop: inset.top }}>
      <View style={styles.header}>
        <IconButton label={t('Skip')} onPress={() => finish()}><X size={24} color={muted} /></IconButton>
        <View accessible accessibilityRole="progressbar" accessibilityLabel={t('Progress')} accessibilityValue={{ min: 1, max: steps.length, now: index + 1 }} style={styles.track}>
          <Animated.View style={[styles.bar, { backgroundColor: PAINT.main, width: progress.interpolate({ inputRange: [0, 1], outputRange: ['0%', '100%'] }) }]}><View style={[styles.shine, { backgroundColor: PAINT.shine }]} /></Animated.View></View>
      </View>
      <ScrollView keyboardShouldPersistTaps="handled" style={{ flex: 1 }} contentContainerStyle={styles.scene}>
        <Pop key={step.id} style={{ alignItems: 'center' }}><View style={styles.bubble}><Text accessibilityRole="header" style={styles.title}>{t(step.title, { name: called })}</Text>{!typing && <Text style={styles.text}>{t(step.text)}</Text>}</View><View style={styles.tail} /></Pop>
        <View style={{ alignItems: 'center' }}><View style={[styles.shadow, { backgroundColor: COLOURS[look.colour][0] + '30', width: size * .86, height: size * .86, borderRadius: size, bottom: 17 - size * .43 }]} /><Bit look={shown} state={blocked || !last ? step.state : 'done'} shifts={step.id === 'team' && shifts} size={size} /></View>
        <View key={step.id + '-props'} style={[styles.props, (step.id === 'customers' || last) && { flexDirection: 'column', flexWrap: 'nowrap', alignItems: 'stretch' }]}>
          {step.cards?.map((card, i) => <Pop key={card.title} delay={350 + i * 550} style={[styles.card, card.from === 'them' && { alignSelf: 'flex-start', borderBottomLeftRadius: 4 }, card.from === 'kami' && { alignSelf: 'flex-end', borderBottomRightRadius: 4, backgroundColor: PAINT.main, borderColor: PAINT.edge }]}>
            <Text style={[styles.cardTitle, card.from === 'kami' && { color: PAINT.on }]}>{t(card.title)}</Text>{card.detail && <Text style={{ color: muted, fontSize: 13 }}>{t(card.detail)}</Text>}</Pop>)}
          {step.id === 'team' && crew.map((id, i) => <Pop key={id} delay={i * 120}><Bit look={CAST[id]} state="working" size={62} /></Pop>)}
          {step.id === 'hello' && <TextInput accessibilityLabel={t('Name')} value={draft} onChangeText={setDraft} placeholder="Kami" placeholderTextColor={muted} maxLength={40} autoCapitalize="words" autoCorrect={false} returnKeyType="next" onSubmitEditing={() => go(1)} style={styles.name} />}
          {step.id === 'manner' && <><Pop key={manner?.id ?? 'own'} style={[styles.card, styles.sample]}><Text accessibilityLiveRegion="polite" numberOfLines={5} style={[styles.cardTitle, { color: PAINT.on, lineHeight: 22 }]}>{manner ? t(manner.sample) : own}</Text></Pop>
            <View accessibilityLabel={t('Personality')} style={styles.manners}>{[...own ? [undefined] : [], ...manners].map(item => <Pressable key={item?.id ?? 'own'} accessibilityRole="button" accessibilityState={{ selected: manner === item }} onPress={() => save({ personality: item ? mannerText(item, t) : own })}
              style={({ pressed }) => [styles.choice, { paddingHorizontal: 20 }, manner === item && { borderColor: PAINT.main, backgroundColor: PAINT.main + '1f' }, pressed && styles.down]}><Text style={styles.cardTitle}>{t(item?.label ?? 'My own words')}</Text></Pressable>)}</View></>}
          {step.id === 'design' && <><Swatches look={look} centered onChange={look => save({ look })} /><Shapes look={look} centered bodies={starterShapes} onChange={look => save({ look })} />
            <Pressable accessibilityRole="button" onPress={() => save({ look: surprise(look) })} style={({ pressed }) => [styles.choice, { paddingHorizontal: 20 }, pressed && styles.down]}><Text style={styles.cardTitle}>{t('Surprise me')}</Text></Pressable></>}
          {last && goals.map(item => <Pressable key={item.id} accessibilityRole="button" accessibilityState={{ selected: goal === item }} onPress={() => setGoal(item)} style={({ pressed }) => [styles.choice, goal === item && { borderColor: PAINT.main, backgroundColor: PAINT.main + '1f' }, pressed && styles.down]}>
            <Bit look={{ ...look, body: body(item) }} size={36} still /><Text style={[styles.cardTitle, { flex: 1 }]}>{t(item.label)}</Text></Pressable>)}
        </View>
      </ScrollView>
      <View style={[styles.footer, { paddingBottom: typing ? 12 : Math.max(inset.bottom, 16) }]}>
        {index > 0 && <Pressable accessibilityRole="button" onPress={() => go(index - 1)} style={({ pressed }) => [styles.button, styles.back, pressed && styles.down]}><Text style={[styles.buttonText, { color: muted }]}>{t('Back')}</Text></Pressable>}
        <Pressable accessibilityRole="button" accessibilityState={{ disabled: blocked }} disabled={blocked} onPress={() => last ? finish(goal?.prompt ? t(goal.prompt) : undefined) : go(index + 1)}
          style={({ pressed }) => [styles.button, { flex: 1 }, blocked ? styles.off : { backgroundColor: PAINT.main, borderColor: PAINT.edge }, pressed && styles.down]}><Text style={[styles.buttonText, { color: blocked ? muted : PAINT.on }]}>{t(last ? 'Let’s go' : 'Continue')}</Text></Pressable>
      </View>
    </KeyboardAvoidingView>
  </Modal>
}

const styles = StyleSheet.create({
  header: { flexDirection: 'row', alignItems: 'center', gap: 10, paddingLeft: 8, paddingRight: 20, paddingTop: 8 },
  track: { flex: 1, height: 16, borderRadius: 8, backgroundColor: '#e9eaec', overflow: 'hidden' },
  bar: { height: 16, borderRadius: 8, paddingHorizontal: 8, paddingTop: 4 },
  shine: { height: 4, borderRadius: 2 },
  scene: { flexGrow: 1, alignItems: 'center', justifyContent: 'center', gap: 16, padding: 20 },
  bubble: { maxWidth: 420, paddingVertical: 16, paddingHorizontal: 22, borderWidth: 2, borderColor: '#dcdee1', borderRadius: 20, backgroundColor: '#fff' },
  tail: { width: 16, height: 16, marginTop: -9, borderColor: '#dcdee1', borderRightWidth: 2, borderBottomWidth: 2, backgroundColor: '#fff', transform: [{ rotate: '45deg' }] },
  title: { color: ink, fontSize: 23, fontWeight: '800', textAlign: 'center' },
  text: { color: muted, fontSize: 16, lineHeight: 23, textAlign: 'center', marginTop: 6 },
  shadow: { position: 'absolute', transform: [{ scaleY: .14 }] },
  props: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'center', gap: 10, width: '100%', maxWidth: 420, minHeight: 84 },
  card: { gap: 3, paddingVertical: 11, paddingHorizontal: 16, borderWidth: 2, borderBottomWidth: 4, borderColor: '#dcdee1', borderRadius: 16, backgroundColor: '#fff' },
  cardTitle: { color: ink, fontSize: 15, fontWeight: '600' },
  choice: { flexDirection: 'row', alignItems: 'center', gap: 12, minHeight: 50, paddingHorizontal: 14, borderWidth: 2, borderBottomWidth: 4, borderColor: '#dcdee1', borderRadius: 16, backgroundColor: '#fff' },
  name: { width: '100%', maxWidth: 340, minHeight: 60, paddingHorizontal: 18, borderWidth: 2, borderBottomWidth: 4, borderColor: '#dcdee1', borderRadius: 16, backgroundColor: '#fff', color: ink, fontSize: 21, fontWeight: '600', textAlign: 'center' },
  sample: { width: '100%', maxWidth: 420, minHeight: 84, justifyContent: 'center', borderBottomRightRadius: 4, backgroundColor: PAINT.main, borderColor: PAINT.edge },
  manners: { width: '100%', flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'center', gap: 10, marginTop: 10 },
  footer: { flexDirection: 'row', gap: 12, paddingTop: 14, paddingHorizontal: 20, borderTopWidth: 2, borderColor: '#e9eaec' },
  button: { minHeight: 54, alignItems: 'center', justifyContent: 'center', paddingHorizontal: 22, borderRadius: 16, borderBottomWidth: 4 },
  back: { borderWidth: 2, borderColor: '#dcdee1', backgroundColor: '#fff' },
  off: { backgroundColor: '#e9eaec', borderColor: '#dcdee1' },
  down: { transform: [{ translateY: 2 }] },
  buttonText: { fontSize: 17, fontWeight: '700' },
})
