import { useState } from 'react'
import { Pressable, StyleSheet, Text } from 'react-native'
import { Archive, FolderInput, Hash, LogOut, Pencil } from 'lucide-react-native'
import type { Topic } from '../../../frontend/src/tasks/duties'
import type { SessionRow } from '../api'
import { MenuRow } from '../apps/AppHistory'
import { useLocale } from '../locale'
import { Button, Field, Hint, ink, s, Sheet, SheetScroll } from '../ui'

/** What the owner does with a chat or topic of the list. */
export type Doing = { kind: 'chat' | 'rename' | 'move' | 'make-topic'; row: SessionRow } | { kind: 'topic' | 'rename-topic'; topic: Topic } | { kind: 'new-topic' }

/** Asks for one name, and stays open with the reason when it cannot be saved. */
export function NameSheet({ title, label, initial = '', problem, save, close }: { title: string; label: string; initial?: string; problem: string; save: (name: string) => Promise<(() => void) | void>; close: () => void }) {
  const { t } = useLocale()
  const [name, setName] = useState(initial), [busy, setBusy] = useState(false), [failed, setFailed] = useState(false)
  return <Sheet title={t(title)} onClose={close} beforeDismiss={dismiss => { if (!busy) dismiss() }}>{afterClose => {
    const submit = () => {
      if (!name.trim() || busy) return
      setBusy(true); setFailed(false)
      save(name.trim()).then(next => afterClose(() => next?.()), () => { setFailed(true); setBusy(false) })
    }
    return <SheetScroll>
      <Field label={t(label)} autoCapitalize="sentences" value={name} onChangeText={setName} maxLength={160} autoFocus editable={!busy} returnKeyType="done" onSubmitEditing={submit} />
      <Hint error>{failed ? t(problem) : ''}</Hint>
      <Button label={t('Save')} primary busy={busy} disabled={!name.trim()} onPress={submit} />
    </SheetScroll>
  }}</Sheet>
}

/** Lets the owner pick where a chat belongs. */
export function MoveSheet({ topics, move, close }: { topics: Topic[]; move: (topic: string) => Promise<unknown>; close: () => void }) {
  const { t } = useLocale(), [busy, setBusy] = useState(false), [failed, setFailed] = useState(false)
  return <Sheet title={t('Move to a topic')} onClose={close} beforeDismiss={dismiss => { if (!busy) dismiss() }}>{afterClose => <SheetScroll>
    <Hint error>{failed ? t('Could not move the chat. Try again.') : ''}</Hint>
    {topics.map(topic => <Pressable key={topic.slug} accessibilityRole="button" disabled={busy} onPress={() => {
      setBusy(true); setFailed(false)
      move(topic.slug).then(() => afterClose(() => {}), () => { setFailed(true); setBusy(false) })
    }} style={({ pressed }) => [s.row, styles.choice, (pressed || busy) && s.pressed]}><Hash size={19} color={ink} /><Text numberOfLines={1} style={[s.body, { flex: 1 }]}>{topic.title}</Text></Pressable>)}
  </SheetScroll>}</Sheet>
}

/** What a long press on a chat offers. */
export function ChatSheet({ title, row, movable, next, moveOut, archive, close }: {
  title: string; row: SessionRow; /** There is another topic for it. */ movable: boolean; next: (doing: Doing) => void; moveOut: () => void; archive: () => void; close: () => void
}) {
  const { t } = useLocale()
  return <Sheet title={title} onClose={close}>{afterClose => <SheetScroll>
    <MenuRow icon={Pencil} label={t('Rename chat')} onPress={() => afterClose(() => next({ kind: 'rename', row }))} />
    {movable && <MenuRow icon={FolderInput} label={t('Move to a topic')} onPress={() => afterClose(() => next({ kind: 'move', row }))} />}
    {row.topic ? <MenuRow icon={LogOut} label={t('Move out of the topic')} onPress={() => afterClose(moveOut)} />
      : <MenuRow icon={Hash} label={t('Make this a topic')} onPress={() => afterClose(() => next({ kind: 'make-topic', row }))} />}
    <MenuRow icon={Archive} label={t('Archive chat')} onPress={() => afterClose(archive)} />
  </SheetScroll>}</Sheet>
}

export function TopicActionsSheet({ topic, next, archive, close }: { topic: Topic; next: (doing: Doing) => void; archive: () => void; close: () => void }) {
  const { t } = useLocale()
  return <Sheet title={topic.title} onClose={close}>{afterClose => <SheetScroll>
    <MenuRow icon={Pencil} label={t('Rename topic')} onPress={() => afterClose(() => next({ kind: 'rename-topic', topic }))} />
    <MenuRow icon={Archive} label={t('Archive topic')} onPress={() => afterClose(archive)} />
  </SheetScroll>}</Sheet>
}

const styles = StyleSheet.create({ choice: { minHeight: 48, paddingHorizontal: 8 } })
