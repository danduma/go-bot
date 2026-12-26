import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { ShieldAlert } from 'lucide-react'
import { answerApproval, readWaiting } from '../../api/controller'
import { useLocale } from '../../locale'
import type { TranscriptCache } from '../transcriptCache'
import { ChatApprovals, visibleApprovals, type SavedApproval } from './approval'
import { CardFrame } from './CardView'

export function WaitingApprovalCards({ chat, userId, cache, drafts, onChange }: { onChange: () => void; chat: string; userId: string; cache: TranscriptCache; drafts?: readonly { id: string }[] }) {
  const { t } = useLocale()
  const list = useMemo(() => new ChatApprovals(chat, () => readWaiting(userId)), [chat, userId])
  const state = useSyncExternalStore(list.subscribe, list.get)
  useEffect(() => list.follow(cache), [list, cache])
  useLayoutEffect(onChange, [onChange, state])
  return <>
    {state.error && <div role="alert" className="feedback">{t('Could not load approvals.')} <button type="button" onClick={() => void list.refresh()}>{t('Retry')}</button></div>}
    {visibleApprovals(state.requests, drafts).map(request => <ApprovalCard key={request.id + '/' + request.hash} request={request} userId={userId} refresh={list.refresh} />)}
  </>
}

function ApprovalCard({ request, userId, refresh }: { request: SavedApproval; userId: string; refresh: () => Promise<void> }) {
  const { t } = useLocale()
  const held = useRef(false)
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  async function decide(allow: boolean) {
    if (held.current) return
    held.current = true; setBusy(true); setError('')
    try { await answerApproval(userId, request, allow); await refresh() }
    catch { setError('The decision could not be sent. Try again.'); await refresh(); held.current = false; setBusy(false) }
  }
  return <div className="message" data-request={request.id} tabIndex={-1}><CardFrame icon={<ShieldAlert size={17} />} title={t('Approval required')} note={request.connection}>
    <strong>{request.title}</strong>
    {request.reason && <p>{request.reason}</p>}
    {request.detail && <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{request.detail}</pre>}
    <small>{t('Allow once applies to this operation only.')}</small>
    {error && <div role="alert" className="feedback">{t(error)}</div>}
    <div className="chat-card-actions">
      <button type="button" className="model-secondary" disabled={busy} onClick={() => void decide(false)}>{t('Don’t allow')}</button>
      <button type="button" className="primary-button" disabled={busy} onClick={() => void decide(true)}>{t('Allow once')}</button>
    </div>
  </CardFrame></div>
}
