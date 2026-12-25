import { useMemo, useSyncExternalStore } from 'react'
import { useLocale } from '../locale'
import { appColors, type AppColors, type AppEnvironment, type AppLook } from './environment'

const variables: Record<keyof AppColors, string> = {
  canvas: '--canvas', surface: '--surface', raised: '--surface-2', ink: '--ink', muted: '--muted', line: '--line',
  accent: '--accent', accentSoft: '--accent-soft', button: '--button-ink', buttonText: '--button-text', danger: '--danger', dangerSoft: '--danger-soft',
}
const root = () => document.documentElement
const reduced = () => matchMedia('(prefers-reduced-motion: reduce)')
const narrow = () => matchMedia('(max-width: 760px)')
function followTheme(tell: () => void) {
  const observer = new MutationObserver(tell)
  observer.observe(root(), { attributes: true, attributeFilter: ['data-theme'] })
  return () => observer.disconnect()
}
const follow = (query: () => MediaQueryList) => (tell: () => void) => {
  const media = query()
  media.addEventListener('change', tell)
  return () => media.removeEventListener('change', tell)
}
const followMotion = follow(reduced), followWidth = follow(narrow)

/** Kami's own colours and settings, for the page of an app. */
export function useWebEnvironment(look?: AppLook): AppEnvironment {
  const { language } = useLocale()
  const dark = useSyncExternalStore(followTheme, () => root().dataset.theme === 'dark')
  const reducedMotion = useSyncExternalStore(followMotion, () => reduced().matches)
  const small = useSyncExternalStore(followWidth, () => narrow().matches)
  const accent = look?.accent, floating = look?.titleBar === 'floating'
  return useMemo(() => {
    const style = getComputedStyle(root())
    const colors = Object.fromEntries(Object.entries(variables).map(([name, variable]) => [name, style.getPropertyValue(variable).trim()])) as AppColors
    // A floating title bar lies over the page, with the heights of .app-toolbar.
    return { dark, colors: appColors(colors, dark, accent), safeArea: { top: floating ? small ? 58 : 68 : 0, right: 0, bottom: 0, left: 0 }, textScale: 1, language, reducedMotion }
  }, [dark, accent, floating, small, language, reducedMotion])
}
