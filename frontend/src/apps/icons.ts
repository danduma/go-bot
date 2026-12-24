import type { AppType } from './bridge'

const icons = { dashboard: 'dashboard', travel: 'map', shopping: 'cart', reading: 'book', work: 'briefcase', finance: 'wallet', health: 'heart', game: 'chess', other: 'layers' } as const satisfies Record<AppType, string>

export function appIconName(type?: string) {
  return type && Object.hasOwn(icons, type) ? icons[type as AppType] : icons.other
}
