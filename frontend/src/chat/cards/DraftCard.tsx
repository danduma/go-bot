import { useState } from 'react'
import { MailCheck, Paperclip } from 'lucide-react'
import { answerDraft } from '../../api/controller'
import { useLocale } from '../../locale'
import { draftFields, editedDraft, keepDraft, type DraftText, type SavedDraft } from './draft'
import { CardFrame } from './CardView'

const labels = { to: 'To', cc: 'Cc', bcc: 'Bcc', subject: 'Subject', body: 'Message' } as const

/** A message the Host holds until the owner sends it. What the card shows is what goes out. */
export function DraftCard({ draft, userId }: { draft: SavedDraft; userId: string }) {
  const { t } = useLocale()
  const [text, setText] = useState(() => editedDraft(draft))
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  function change(patch: Partial<DraftText>) {
    const next = { ...text, ...patch }
    setText(next); keepDraft(draft, next)
  }
  async function decide(send: boolean) {
    if (busy) return
    setBusy(true); setError('')
    // The card goes when the Host no longer lists it.
    try { await answerDraft(userId, draft, send ? text : undefined); keepDraft(draft, undefined) }
    catch { setError('The decision could not be sent. Try again.'); setBusy(false) }
  }
  return <div className="message" data-request={draft.id} tabIndex={-1}><CardFrame icon={<MailCheck size={17} />} title={t('Ready to send')} note={draft.account && t('From {account}', { account: draft.account })}>
    <div className="draft-fields">
      {draftFields.filter(field => draft[field] !== undefined).map(field => <label key={field}>{t(labels[field])}{field === 'body'
        ? <textarea aria-label={t(labels[field])} rows={7} value={text.body} disabled={busy} onChange={event => change({ body: event.target.value })} />
        : <input aria-label={t(labels[field])} value={text[field] ?? ''} disabled={busy} onChange={event => change({ [field]: event.target.value })} />}</label>)}
      {draft.attachments?.map((name, index) => <small key={index}><Paperclip size={12} aria-hidden="true" /> {name}</small>)}
    </div>
    <small>{t('Nothing is sent until you press Send.')}</small>
    {error && <div role="alert" className="feedback">{t(error)}</div>}
    <div className="chat-card-actions">
      <button type="button" className="model-secondary" disabled={busy} onClick={() => void decide(false)}>{t('Don’t send')}</button>
      <button type="button" className="primary-button" disabled={busy || !text.to.trim()} onClick={() => void decide(true)}>{t('Send')}</button>
    </div>
  </CardFrame></div>
}
