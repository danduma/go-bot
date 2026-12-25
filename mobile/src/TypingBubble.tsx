import { useEffect, useRef } from 'react'
import { AccessibilityInfo, Animated, Easing, Platform, StyleSheet, Text, View } from 'react-native'
import { chatCardSurface } from './chatAppearance'
import { muted } from './messageTheme'
import { useReducedMotion } from './ui'

const beat = 1200

/** Shows that Kami is writing: three dots, or an emoji for what it is thinking about. Screen
 *  readers hear only the label, so a new emoji is not read out. */
export function TypingBubble({ label, emoji, active }: { label: string; emoji?: string; active: boolean }) {
  const reduced = useReducedMotion()
  const time = useRef(new Animated.Value(0)).current
  useEffect(() => {
    time.setValue(0)
    if (!active || reduced) return
    const animation = Animated.loop(Animated.timing(time, { toValue: 1, duration: beat, easing: Easing.linear, useNativeDriver: true }))
    animation.start()
    return () => animation.stop()
  }, [active, reduced, time, emoji])
  // Live regions exist only on Android.
  useEffect(() => { if (active && Platform.OS === 'ios') AccessibilityInfo.announceForAccessibility(label) }, [active, label])
  return <View accessible accessibilityLabel={label} accessibilityLiveRegion="polite" style={styles.bubble}>
    <View accessibilityElementsHidden importantForAccessibility="no-hide-descendants" style={styles.inside}>
      {emoji ? <Animated.View style={{ transform: [{ scale: time.interpolate({ inputRange: [0, .5, 1], outputRange: [1, 1.14, 1] }) }] }}>
        <Text allowFontScaling={false} style={styles.emoji}>{emoji}</Text>
      </Animated.View> : [0, 1, 2].map(dot => <Animated.View key={dot} style={[styles.dot, !reduced && {
        opacity: time.interpolate({ inputRange: [0, .15 + dot * .15, .35 + dot * .15, .55 + dot * .15, 1], outputRange: [.35, .35, 1, .35, .35] }),
      }]} />)}
    </View>
  </View>
}

const styles = StyleSheet.create({
  bubble: { ...chatCardSurface, alignSelf: 'flex-start', width: 58, height: 36, justifyContent: 'center' },
  inside: { flexDirection: 'row', alignItems: 'center', justifyContent: 'center', gap: 5 },
  dot: { width: 6, height: 6, borderRadius: 3, backgroundColor: muted },
  emoji: { fontSize: 19, lineHeight: 25 },
})
