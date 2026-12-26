import { useState } from 'react'
import { Text, View } from 'react-native'
import { MailCheck } from 'lucide-react-native'
import { draftFields, editedDraft, keepDraft, type DraftText, type SavedDraft } from '../../../frontend/src/chat/cards/draft'
import type { Controller } from '../api'
import { useLocale } from '../locale'
import { Button, Field, Hint, s } from '../ui'
import { CardFrame } from './CardView'

const labels = { to: 'To', cc: 'Cc', bcc: 'Bcc', subject: 'Subject', body: 'Message' } as const

/** A message the Host holds until the owner sends it. What the card shows is what goes out. */
export function DraftCard({ draft, api }: { draft: SavedDraft; api: Controller }) {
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
    try { await api.answerDraft(draft, send ? text : undefined); keepDraft(draft, undefined) }
    catch { setError('The decision could not be sent. Try again.'); setBusy(false) }
  }
  return <CardFrame request={draft.id} icon={MailCheck} title={t('Ready to send')} note={draft.account && t('From {account}', { account: draft.account })}>
    {draftFields.filter(field => draft[field] !== undefined).map(field => <Field key={field} label={t(labels[field])} value={text[field] ?? ''} editable={!busy} multiline={field === 'body'}
      autoCapitalize={field === 'body' || field === 'subject' ? 'sentences' : 'none'} autoCorrect={field === 'body' || field === 'subject'} onChangeText={value => change({ [field]: value })} />)}
    {draft.attachments?.map((name, index) => <Text key={index} style={s.meta}>📎 {name}</Text>)}
    <Hint>{t('Nothing is sent until you press Send.')}</Hint>
    {!!error && <Hint error>{t(error)}</Hint>}
    <View style={[s.row, { justifyContent: 'flex-end' }]}>
      <Button label={t('Don’t send')} disabled={busy} onPress={() => void decide(false)} />
      <Button primary label={t('Send')} busy={busy} disabled={!text.to.trim()} onPress={() => void decide(true)} />
    </View>
  </CardFrame>
}
