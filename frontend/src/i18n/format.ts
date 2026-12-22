export function weekdayLabels(language: string) {
  const formatter = new Intl.DateTimeFormat(language, { weekday: 'short', timeZone: 'UTC' })
  return Array.from({ length: 7 }, (_, day) => formatter.format(new Date(Date.UTC(2026, 0, 5 + day))))
}

export function intervalLabel(t: (message: string) => string, language: string, count: number, unit: 'second' | 'minute' | 'hour' | 'day') {
  const duration = new Intl.NumberFormat(language, { style: 'unit', unit, unitDisplay: 'long', maximumFractionDigits: 0 }).format(count)
  return t('Every') + ' ' + duration
}
