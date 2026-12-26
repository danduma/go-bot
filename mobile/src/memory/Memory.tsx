import { useEffect, useMemo, useSyncExternalStore } from 'react'
import { ActivityIndicator, Alert, AppState, Pressable, SectionList, StyleSheet, Text, TextInput, useWindowDimensions, View } from 'react-native'
import { ArrowLeft, Pencil, Search, Trash2 } from 'lucide-react-native'
import { plainText } from '../../../frontend/src/chat/plainText'
import { folders, hitLine } from '../../../frontend/src/memory/memory'
import type { MemoryManager, NoteDraft } from '../../../frontend/src/memory/MemoryManager'
import { useLocale } from '../locale'
import { MarkdownText } from '../MarkdownText'
import { Button, Field, Hint, IconButton, ink, muted, quiet, s, Sheet, SheetScroll, wash } from '../ui'

/** What Kami remembers: the notes, and in their place the open one. An edit that is not saved stays when the sheet is closed. */
export function MemorySheet({ manager, close }: { manager: MemoryManager; close: () => void }) {
  const { t } = useLocale()
  useSyncExternalStore(manager.editor.subscribe, manager.editor.snapshot)
  useEffect(() => {
    void manager.refresh()
    // Kami, or another device, may have changed notes meanwhile.
    const listener = AppState.addEventListener('change', state => { if (state === 'active') void manager.refresh() })
    return () => listener.remove()
  }, [manager])
  const { path, note, draft, busy } = manager, shown = draft?.from ?? note
  function remove() {
    if (!note) return
    Alert.alert(t('Delete this note?'), t('“{title}” leaves the memory for good. What was said in your chats stays there.', { title: note.title }), [
      { text: t('Cancel'), style: 'cancel' }, { text: t('Delete'), style: 'destructive', onPress: () => void manager.remove() },
    ])
  }
  const actions = shown && !draft && <>
    <IconButton label={t('Edit note')} disabled={busy} onPress={() => manager.edit()}><Pencil size={19} color={ink} /></IconButton>
    {!shown.fixed && <IconButton label={t('Delete note')} disabled={busy} onPress={remove}><Trash2 size={19} color={ink} /></IconButton>}
  </>
  return <Sheet title={path && shown ? shown.title : t('Memory')} onClose={close} headerAction={path ? actions : undefined}
    onBack={path ? () => manager.open() : undefined}>{path ? <NotePage key={path} manager={manager} /> : <NoteList manager={manager} />}</Sheet>
}

type Row = { path: string; title: string; line: string }

function NoteList({ manager }: { manager: MemoryManager }) {
  const { t } = useLocale(), { height } = useWindowDimensions()
  const version = useSyncExternalStore(manager.list.subscribe, manager.list.snapshot)
  const { found, loaded, failed, searchFailed } = manager
  const sections = useMemo((): { key: string; title: string; data: Row[] }[] => found
    ? found.length ? [{ key: 'found', title: '', data: found.map(hit => ({ path: hit.path, title: hit.title, line: hitLine(hit) })) }] : []
    : folders(manager.notes).map(folder => ({ key: folder.id, title: folder.topic ? folder.label : t(folder.label), data: folder.notes.map(note => ({ path: note.path, title: note.title, line: note.description })) })),
  [manager, version, t])
  // One height, so that the field stays under the finger while the results change.
  return <View style={{ height: height * .72, flexShrink: 1 }}>
    <View style={styles.search}><Search size={17} color={muted} />
      <TextInput accessibilityLabel={t('Search notes')} placeholder={t('Search notes')} placeholderTextColor={quiet} autoCapitalize="none" autoCorrect={false} returnKeyType="search" clearButtonMode="while-editing"
        defaultValue={manager.query} onChangeText={words => manager.search(words)} style={styles.words} />
    </View>
    {failed && <View style={s.row}><View style={{ flex: 1 }}><Hint error>{t('Could not load the notes.')}</Hint></View><Button label={t('Retry')} onPress={() => void manager.refresh()} /></View>}
    <Hint error>{searchFailed ? t('Could not search the notes. Try again.') : ''}</Hint>
    <SectionList style={{ flex: 1 }} contentContainerStyle={styles.notes} sections={sections} keyExtractor={row => row.path} keyboardShouldPersistTaps="handled" keyboardDismissMode="on-drag" stickySectionHeadersEnabled={false}
      renderSectionHeader={({ section }) => section.title ? <Text accessibilityRole="header" style={[s.caption, styles.folder]}>{section.title}</Text> : null}
      renderItem={({ item }) => <Pressable accessibilityRole="button" onPress={() => manager.open(item.path)} style={({ pressed }) => [styles.note, pressed && { backgroundColor: wash }]}>
        <Text style={styles.title}>{item.title}</Text>{!!item.line && <Text numberOfLines={2} style={s.meta}>{plainText(item.line)}</Text>}
      </Pressable>}
      ListEmptyComponent={found ? <Hint>{t('No note has these words.')}</Hint> : !loaded && !failed ? <ActivityIndicator accessibilityLabel={t('Loading…')} color={muted} /> : undefined} />
  </View>
}

function NotePage({ manager }: { manager: MemoryManager }) {
  const { t } = useLocale(), { note, draft, problem } = manager, shown = draft?.from ?? note
  const dates = shown?.starts ? [...new Set([shown.starts, shown.ends].filter(Boolean))].join(' – ') : ''
  return <SheetScroll>
    <Pressable accessibilityRole="button" onPress={() => manager.open()} style={({ pressed }) => [s.row, styles.back, pressed && s.pressed]}><ArrowLeft size={17} color={muted} /><Text style={s.caption}>{t('All notes')}</Text></Pressable>
    {!shown ? manager.gone ? <Hint>{t('This note is not there any more.')}</Hint>
      : manager.unreadable ? <><Hint error>{t('Could not load the note.')}</Hint><Button label={t('Retry')} onPress={() => manager.open(manager.path)} /></>
        : <ActivityIndicator accessibilityLabel={t('Loading…')} color={muted} />
      : <>
        <Text selectable style={s.meta}>{[shown.path, dates].filter(Boolean).join(' · ')}</Text>
        <Hint error>{t(problem)}</Hint>
        {draft ? <Editor manager={manager} draft={draft} /> : note && <>
          {note.broken && <Notice>{t('The first lines of this note cannot be read, so the whole file is shown.')}</Notice>}
          {note.broken ? <Text selectable style={s.body}>{note.text}</Text> : note.text ? <MarkdownText text={note.text} /> : <Hint>{t('This note is empty.')}</Hint>}</>}
      </>}
  </SheetScroll>
}

function Editor({ manager, draft }: { manager: MemoryManager; draft: NoteDraft }) {
  const { t } = useLocale(), { newer, gone } = draft, { busy } = manager
  return <>
    {newer && <Notice>{t('This note was changed elsewhere. Your text is not saved yet. Take over what you need, then save.')}</Notice>}
    {gone && <Notice>{t('This note was deleted elsewhere. Save to put your text back.')}</Notice>}
    {newer && <View style={{ gap: 6 }}><Text style={s.caption}>{t('Newer version')}</Text><View testID="newer-version" style={styles.newer}><MarkdownText text={newer.text} /></View></View>}
    <Field label={t(newer ? 'Your version' : 'Text')} multiline autoFocus autoCapitalize="sentences" editable={!busy} value={draft.text} onChangeText={text => manager.write({ text })} style={{ minHeight: 180 }} />
    {!draft.from.broken && <Field label={t('In short')} autoCapitalize="sentences" editable={!busy} maxLength={500} value={draft.description} onChangeText={description => manager.write({ description })} />}
    <Button primary label={t(busy ? 'Saving…' : newer ? 'Save my version' : 'Save')} busy={busy} onPress={() => void manager.save()} />
    <Button label={t(newer ? 'Use the newer version' : 'Discard changes')} disabled={busy} onPress={() => manager.discard()} />
  </>
}

function Notice({ children }: { children: string }) {
  return <Text accessibilityRole="alert" accessibilityLiveRegion="polite" style={styles.notice}>{children}</Text>
}

const styles = StyleSheet.create({
  search: { flexDirection: 'row', alignItems: 'center', gap: 9, minHeight: 46, paddingHorizontal: 14, marginBottom: 6, borderRadius: 23, backgroundColor: wash },
  words: { flex: 1, alignSelf: 'stretch', color: ink, fontSize: 16, paddingVertical: 0 },
  notes: { paddingBottom: 16 },
  folder: { paddingTop: 16, paddingBottom: 4, paddingHorizontal: 8 },
  note: { minHeight: 48, justifyContent: 'center', gap: 2, paddingHorizontal: 8, paddingVertical: 8, borderRadius: 12 },
  title: { color: ink, fontSize: 16, lineHeight: 22 },
  back: { minHeight: 44, alignSelf: 'flex-start', paddingRight: 12 },
  notice: { color: ink, fontSize: 14, lineHeight: 21, padding: 13, borderRadius: 13, backgroundColor: wash },
  newer: { paddingHorizontal: 13, paddingVertical: 10, borderRadius: 14, backgroundColor: '#fff' },
})
