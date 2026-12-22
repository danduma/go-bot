import { Component, lazy, Suspense, type ComponentType, type ReactNode } from 'react'
import { useLocale } from '../locale'

const loaders: (() => Promise<unknown>)[] = []

/** A part of the app that downloads separately from the chat. */
export function separate<Props>(load: () => Promise<ComponentType<Props>>) {
  loaders.push(load)
  return lazy(async () => ({ default: await load() }))
}

/** Fetches every separate part once the browser has nothing else to do, so pages open at once. */
export function fetchPagesWhenIdle() {
  const fetchAll = () => { for (const load of loaders) void load().catch(() => {}) }
  if ('requestIdleCallback' in window) window.requestIdleCallback(fetchAll, { timeout: 5000 })
  else setTimeout(fetchAll, 2000)
}

class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  render() { return this.state.failed ? <Unavailable /> : this.props.children }
}

function Unavailable() {
  const { t } = useLocale()
  return <div className="chat-status" role="alert">{t('This page could not be loaded.')} <button type="button" className="text-button" onClick={() => window.location.reload()}>{t('Reload')}</button></div>
}

/** Holds a separately downloaded page. `name` changes with the page, which clears an earlier failure. */
export function Page({ name, children }: { name: string; children: ReactNode }) {
  return <Boundary key={name}><Suspense fallback={null}>{children}</Suspense></Boundary>
}
