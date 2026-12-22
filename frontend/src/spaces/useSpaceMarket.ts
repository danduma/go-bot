import { useCallback, useEffect, useRef, useState } from 'react'
import { useSpaceCache } from './cacheContext'
import type { SpaceRequest } from './bridge'
import { marketPath, type MarketView } from './market'

export function useSpaceMarket(request: SpaceRequest, language: string, active = true) {
  const cache = useSpaceCache()
  const [view, setView] = useState<MarketView>(), [error, setError] = useState(''), [loading, setLoading] = useState(true)
  const [submitting, setSubmitting] = useState<string>()
  const generation = useRef(0), mounted = useRef(false)
  const refresh = useCallback(async () => {
    const current = ++generation.current
    try {
      const result = await request<MarketView>(marketPath)
      if (mounted.current && current === generation.current) { setView(result); setError('') }
    } catch { if (mounted.current && current === generation.current) setError('Could not load the Space market. Please retry.') }
    finally { if (mounted.current && current === generation.current) setLoading(false) }
  }, [request])
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false; generation.current++ }
  }, [])
  useEffect(() => {
    if (!active) return
    void refresh()
    const timer = setInterval(() => void refresh(), 3000)
    return () => { generation.current++; clearInterval(timer) }
  }, [refresh, active])
  useEffect(() => cache.subscribe('@spaces', () => { if (active) void refresh() }), [cache, active, refresh])
  useEffect(() => { if (view) void cache.installed(view.installations) }, [cache, view])
  async function start(id: string, action: 'install' | 'update') {
    if (submitting) return
    setSubmitting(id); setError('')
    ++generation.current
    try {
      const result = await request<MarketView>(`${marketPath}/${encodeURIComponent(id)}/${action}`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ language })
      })
      if (action === 'update') void cache.followUpdate(id)
      if (mounted.current) { ++generation.current; setView(result) }
    } catch { if (mounted.current) setError(action === 'update' ? 'Could not start the update. Please retry.' : 'Could not start installation. Please retry.') }
    finally { if (mounted.current) setSubmitting(undefined) }
  }
  return { view, error, loading, submitting, refresh, install: (id: string) => start(id, 'install'), update: (id: string) => start(id, 'update') }
}
