// Derives the dark theme from the light one by turning lightness around and
// keeping the hue. White stays just above black so cards remain visible.
function parse(color: string): [number, number, number, number] | undefined {
  if (color === 'white') return [255, 255, 255, 1]
  if (color === 'black') return [0, 0, 0, 1]
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i.exec(color)?.[1]
  if (hex) {
    const full = hex.length === 3 ? hex.replace(/./g, '$&$&') : hex
    const at = (i: number) => parseInt(full.slice(i, i + 2), 16)
    return [at(0), at(2), at(4), full.length === 8 ? Math.round(at(6) / 2.55) / 100 : 1]
  }
  const rgb = /^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*(?:,\s*([\d.]+)\s*)?\)$/.exec(color)
  return rgb ? [+rgb[1], +rgb[2], +rgb[3], rgb[4] === undefined ? 1 : +rgb[4]] : undefined
}

function darkLightness(l: number) {
  if (l >= .985) return .075 // Cards and pages
  if (l >= .955) return .095 // Quiet surfaces
  if (l >= .8) return .12 + (.955 - l) * .85 // Buttons, bubbles and lines
  return Math.min(.95, 1.02 - l * .75)
}

export function darkColor(color: string): string {
  const parsed = parse(color)
  if (!parsed) return color
  // A thin dark film dims the page behind a sheet in both themes.
  if (parsed[3] < .3 && parsed[0] < 40 && parsed[1] < 40 && parsed[2] < 40) return 'rgba(0,0,0,.55)'
  const [r, g, b] = parsed.map(value => value / 255), alpha = parsed[3]
  const max = Math.max(r, g, b), min = Math.min(r, g, b), l = (max + min) / 2, span = max - min
  const s = span ? span / (1 - Math.abs(2 * l - 1)) : 0
  const hue = !span ? 0 : max === r ? ((g - b) / span + 6) % 6 : max === g ? (b - r) / span + 2 : (r - g) / span + 4
  const next = darkLightness(l), chroma = (1 - Math.abs(2 * next - 1)) * Math.min(s, .6), base = next - chroma / 2
  const x = chroma * (1 - Math.abs(hue % 2 - 1))
  const channels = [[chroma, x, 0], [x, chroma, 0], [0, chroma, x], [0, x, chroma], [x, 0, chroma], [chroma, 0, x]][Math.floor(hue) % 6]
  return 'rgba(' + channels.map(value => Math.round((value + base) * 255)).join(',') + ',' + alpha + ')'
}
