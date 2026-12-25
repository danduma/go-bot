import type { AppColors, AppEnvironment } from '../../../build/apps/sdk/shell.ts'
export type { AppColors, AppEnvironment }

/** From kami.json, read by the Host from the live build. */
export type AppLook = { name?: string; icon?: string; accent?: string; titleBar?: 'standard' | 'accent' | 'floating' }

const channels = (hex: string) => [1, 3, 5].map(at => parseInt(hex.slice(at, at + 2), 16))
const hex = (values: number[]) => '#' + values.map(value => Math.round(value).toString(16).padStart(2, '0')).join('')
const mix = (color: string, other: string, part: number) => { const a = channels(color), b = channels(other); return hex(a.map((value, at) => value + (b[at] - value) * part)) }
function luminance(color: string) {
  const [r, g, b] = channels(color).map(value => { const x = value / 255; return x <= .04045 ? x / 12.92 : ((x + .055) / 1.055) ** 2.4 })
  return .2126 * r + .7152 * g + .0722 * b
}
export function contrast(a: string, b: string) {
  const [high, low] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (high + .05) / (low + .05)
}

/** Kami's colours with an app's own accent. Filled areas keep it; for text it moves until it can be read in this theme. */
export function appColors(colors: AppColors, dark: boolean, accent?: string): AppColors {
  if (!accent || !/^#[0-9a-f]{6}$/i.test(accent)) return colors
  const canvas = dark ? '#141416' : '#ffffff'
  let shade = accent.toLowerCase()
  for (let step = 1; step <= 20 && contrast(shade, canvas) < 4.5; step++) shade = mix(accent, dark ? '#ffffff' : '#000000', step / 20)
  return {
    ...colors, accent: shade, accentSoft: mix(canvas, shade, dark ? .22 : .12), button: accent.toLowerCase(),
    buttonText: contrast(accent, '#ffffff') >= contrast(accent, '#141416') ? '#ffffff' : '#141416',
  }
}

/** Behind a page that sets no background. Apps made without Kami's colours expect white, also in the dark theme. */
export const bareCanvas = '#ffffff'
