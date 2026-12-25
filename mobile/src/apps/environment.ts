import { useMemo } from 'react'
import { Platform, useWindowDimensions } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { appColors, type AppColors, type AppEnvironment, type AppLook } from '../../../frontend/src/apps/environment'
import { useLocale } from '../locale'
import { dark } from '../theme'
import { accent, danger, ink, line, muted, useReducedMotion, wash } from '../ui'

const colors: AppColors = {
  canvas: '#ffffff', surface: '#f7f7f8', raised: wash, ink, muted, line, accent, accentSoft: wash,
  button: accent, buttonText: '#ffffff', danger, dangerSoft: '#fbeeee',
}
/** The height of an app's title bar below the status bar. */
export const appBar = (compact: boolean) => compact ? 48 : 66

/** This phone's colours and settings, for the page of an app. */
export function usePhoneEnvironment(look?: AppLook): AppEnvironment {
  const { width, height, fontScale } = useWindowDimensions(), inset = useSafeAreaInsets()
  const { language } = useLocale(), reducedMotion = useReducedMotion()
  const accentColor = look?.accent
  // Kami's bars keep the page clear of the top and bottom, unless the title bar floats over it.
  const top = look?.titleBar === 'floating' ? inset.top + appBar(width > height) : 0
  const { left, right } = inset
  // Android's web view already enlarges text with the system.
  const textScale = Platform.OS === 'ios' ? Math.min(2, Math.max(.8, fontScale)) : 1
  return useMemo(() => ({ dark, colors: appColors(colors, dark, accentColor), safeArea: { top, right, bottom: 0, left }, textScale, language, reducedMotion }),
    [accentColor, top, left, right, textScale, language, reducedMotion])
}
