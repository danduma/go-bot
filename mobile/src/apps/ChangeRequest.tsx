import { useRef, useState } from 'react'
import { View } from 'react-native'
import { ChatComposer } from '../ChatComposer'
import { useLocale } from '../locale'
import { Button, Hint } from '../ui'
import { changeText } from '../../../frontend/src/apps/changeText'
import { appBuildText } from './strings'

/** Sending uses the app's own chat; opening this box does not request a new build. */
export function ChangeRequest({ send, openChat }: { send: (text: string) => Promise<boolean>; openChat?: () => void }) {
  const { language, t } = useLocale()
  const [open, setOpen] = useState(false), [draft, setDraft] = useState('')
  const [status, setStatus] = useState<'changeSent' | 'changeFailed'>()
  const [sending, setSending] = useState(false), busy = useRef(false)
  async function submit() {
    if (busy.current || !draft.trim()) return
    busy.current = true; setSending(true); setStatus(undefined)
    try {
      if (await send(draft)) { setDraft(''); setOpen(false); setStatus('changeSent') }
    } catch { setStatus('changeFailed') }
    finally { busy.current = false; setSending(false) }
  }
  return <View style={{ paddingHorizontal: 14, paddingVertical: 6, gap: 6 }}>
    {open ? <ChatComposer value={draft} onChangeText={setDraft} editable={!sending}
      accessibilityLabel={appBuildText(language, 'changePlaceholder')} placeholder={appBuildText(language, 'changePlaceholder')}>
      <Button label={t('取消')} disabled={sending} onPress={() => setOpen(false)} />
      <Button label={appBuildText(language, 'sendChange')} disabled={sending || !draft.trim()} onPress={() => void submit()} />
    </ChatComposer> : <Button label={changeText(language, 'change')} onPress={() => { setOpen(true); setStatus(undefined) }} />}
    {status && <Hint error={status === 'changeFailed'}>{appBuildText(language, status)}</Hint>}
    {status === 'changeSent' && openChat && <Button label={changeText(language, 'chat')} onPress={openChat} />}
  </View>
}
