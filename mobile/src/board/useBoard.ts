import { useCallback, useEffect, useMemo, useState } from 'react'
import { AppState } from 'react-native'
import { boardApi, type Board } from '../../../frontend/src/board/board'
import { ApiError, type Controller } from '../api'

/** Keeps the pages current while one is open. */
export function useBoard(api: Controller, active: boolean) {
  const calls = useMemo(() => boardApi((path, init) => api.request(path, init)), [api])
  const [board, setBoard] = useState<Board>()
  const [error, setError] = useState('')
  const [off, setOff] = useState(false)
  const load = useCallback(async () => {
    try { setBoard(await calls.load()); setError('') }
    catch { setError('Could not load this page.') }
  }, [calls])
  const running = board?.running ?? false
  useEffect(() => {
    if (!active) return
    void load()
    api.proactiveSettings().then(status => setOff(!status.enabled)).catch(() => {})
    const timer = setInterval(() => { if (AppState.currentState === 'active') void load() }, running ? 4000 : 20000)
    const foreground = AppState.addEventListener('change', state => { if (state === 'active') void load() })
    return () => { clearInterval(timer); foreground.remove() }
  }, [active, load, running, api])

  /** Shows a change at once and returns to the saved state if it fails. */
  async function change(preview: (board: Board) => Board, save: () => Promise<unknown>) {
    setBoard(current => current && preview(current))
    try { await save(); setError('') }
    catch { setError('Could not save. Try again.'); await load(); return false }
    return true
  }
  async function refresh() {
    try { await calls.refresh(); setBoard(current => current && { ...current, running: true }); setTimeout(() => void load(), 2500) }
    catch (issue) { if (issue instanceof ApiError && issue.code === 'proactive_disabled') setOff(true); else setError('Could not save. Try again.') }
  }
  async function turnOn() {
    try { await api.saveProactiveSettings(true); setOff(false); setBoard(current => current && { ...current, running: true }) }
    catch { setError('Could not save. Try again.') }
  }
  return { board, calls, error, off, load, change, refresh, turnOn }
}
export type BoardState = ReturnType<typeof useBoard>
