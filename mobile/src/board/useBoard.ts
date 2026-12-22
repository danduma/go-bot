import { useEffect, useMemo } from 'react'
import { AppState } from 'react-native'
import { boardApi } from '../../../frontend/src/board/board'
import { useBoardState, type BoardPageState } from '../../../frontend/src/board/useBoardState'
import type { Controller } from '../api'

const awake = () => AppState.currentState === 'active'

/** Keeps the pages current while one is open. */
export function useBoard(api: Controller, active: boolean) {
  const client = useMemo(() => ({
    calls: boardApi((path, init) => api.request(path, init)),
    proactive: { enabled: async () => (await api.proactiveSettings()).enabled, turnOn: () => api.saveProactiveSettings(true) },
  }), [api])
  const state = useBoardState(client.calls, client.proactive, awake, active)
  const { load } = state
  useEffect(() => {
    if (!active) return
    const foreground = AppState.addEventListener('change', next => { if (next === 'active') void load() })
    return () => foreground.remove()
  }, [active, load])
  return state
}
export type BoardState = BoardPageState
