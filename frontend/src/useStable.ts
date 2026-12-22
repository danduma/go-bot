import { useCallback, useLayoutEffect, useRef } from 'react'

/** One function identity for the life of a component that always runs the latest version. */
export function useStable<Args extends unknown[], Result>(run: (...args: Args) => Result) {
  const latest = useRef(run)
  useLayoutEffect(() => { latest.current = run })
  return useCallback((...args: Args) => latest.current(...args), [])
}
