import { useEffect, useState } from 'react'
import { useCards } from '../chat/cards/useCards'
import { useAuthorization } from '../extensions/useAuthorization'
import { useMCPAuthorization } from '../extensions/useMCPAuthorization'
import type { ConnectFlow } from './connectChat'

/** Reuse Settings' authorization authority and receivers from the saved card. */
export function useConnectAuthorization(flow: ConnectFlow | undefined, load: () => Promise<void>) {
  const { calls } = useCards()
  const { api, mcp: mcpAPI, cache } = calls.connectionAuthorization
  const authorization = useAuthorization(api, cache)
  const mcp = useMCPAuthorization(mcpAPI, cache, [], flow?.connectionId)
  const [opening, setOpening] = useState(false), [failed, setFailed] = useState(false)
  useEffect(() => calls.onConnectionChange(() => { authorization.reload(); mcp.reload() }), [calls, authorization.reload, mcp.reload])
  const authorized = authorization.attempt?.status === 'authorized' || mcp.attempt?.phase === 'authorized'
  useEffect(() => { if (authorized) void load() }, [authorized, load])
  /** `target` is the answer to the tap that led here, which is newer than the last read. */
  async function signIn(target = flow) {
    if (opening || !target?.connectionId) return
    setOpening(true); setFailed(false)
    let opened: boolean | undefined
    try {
      if (target.method === 'signin') {
        const view = await mcpAPI.list()
        const server = view.status.servers.find(server => server.name === target.connectionId)
        if (!server) throw Error('Connection unavailable')
        opened = await mcp.open(server)
      } else {
        const key = 'connector/' + target.connectionId
        // Read current admission state on every tap, including after a reload.
        const entry = (await api.list()).find(entry => entry.key === key)
        if (entry?.inFlight && entry.attemptId) opened = await authorization.open(entry.attemptId)
        else opened = await authorization.start(key, 'browser')
      }
    } catch { opened = false }
    // The dialog did not open, so the card itself has to say so.
    if (opened === false) setFailed(true)
    setOpening(false)
  }
  return { authorization, mcp, signIn, opening, failed }
}
