const limit = 3
/** Newest first. The same list comes back when nothing changed, so that React can stop. */
export function recentApps(recent: string[], selected: string | undefined, deleted: (id: string) => boolean) {
  const next = [...(selected ? [selected] : []), ...recent.filter(id => id !== selected)].filter(id => !deleted(id)).slice(0, limit)
  return next.length === recent.length && next.every((id, at) => id === recent[at]) ? recent : next
}
