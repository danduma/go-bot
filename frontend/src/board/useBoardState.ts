import { useEffect, useMemo, useSyncExternalStore } from 'react'
import { BoardState, type BoardCalls, type ProactiveSwitch } from './boardState'

/** Keeps a page current while it is open. `awake` is false while the app is hidden. */
export function useBoardState(calls: BoardCalls, proactive: ProactiveSwitch, awake: () => boolean, active = true) {
  const state = useMemo(() => new BoardState(calls, proactive), [calls, proactive])
  const { board, loadError, saveError, off } = useSyncExternalStore(state.subscribe, state.snapshot)
  const running = board?.running ?? false
  useEffect(() => {
    if (!active) return
    void state.load()
    void state.checkProactive()
  }, [active, state])
  useEffect(() => {
    if (!active) return
    const timer = setInterval(() => { if (awake()) state.poll() }, running ? 4000 : 20000)
    return () => clearInterval(timer)
  }, [active, state, running, awake])
  return { board, calls, off, error: saveError || loadError, load: state.load, change: state.change, refresh: state.refresh, turnOn: state.turnOn }
}
export type BoardPageState = ReturnType<typeof useBoardState>
