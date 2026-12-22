import type { ComponentRef, ReactNode, Ref } from 'react'
import { Image, Pressable, ScrollView, StyleSheet, Text, TextInput, View, type TextInputProps } from 'react-native'
import { FileText, ImagePlus, Images, X } from 'lucide-react-native'
import { FileIcon } from './FileIcon'
import type { LibraryEntry } from './library'
import { useLocale } from './locale'
import { accent, edge, glass, IconButton, ink, muted, Panel, s, Sheet, SheetScroll, TintIcon } from './ui'

type Props = TextInputProps & { inputRef?: Ref<ComponentRef<typeof TextInput>>; children: ReactNode }

export function ChatComposer({ inputRef, children, style, ...input }: Props) {
  return <View style={composerStyles.composer}>
    <TextInput ref={inputRef} multiline placeholderTextColor={muted} {...input} style={[composerStyles.input, style]} />
    <View style={composerStyles.toolbar}>{children}</View>
  </View>
}

export function DraftAttachments({ items, remove }: { items: LibraryEntry[]; remove: (id: string) => void }) {
  const { t } = useLocale()
  if (!items.length) return null
  return <View style={composerStyles.draftRail}>
    <Text style={s.caption}>{t('草稿')} ({items.length})</Text>
    <ScrollView horizontal keyboardShouldPersistTaps="always" showsHorizontalScrollIndicator={false} contentContainerStyle={{ alignItems: 'center', gap: 6 }}>
      {items.map(item => <View key={item.id} style={composerStyles.chip}>
        {item.kind === 'image' ? <Image source={{ uri: item.uri }} style={{ width: 29, height: 29, borderRadius: 7 }} /> : <FileIcon name={item.name} size={29} />}
        <Text style={composerStyles.chipName} numberOfLines={1}>{item.name}</Text>
        <IconButton label={t('移除') + ' ' + item.name} onPress={() => remove(item.id)}><X size={15} color={muted} /></IconButton>
      </View>)}
    </ScrollView>
  </View>
}

export function AttachmentToolbarSheet({ close, photos, images, files }: { close: () => void; photos: () => void; images: () => void; files: () => void }) {
  const { t } = useLocale()
  return <Sheet title={t('工具栏')} raised={122} onClose={close}>{afterClose => <SheetScroll>
    <Panel style={{ paddingHorizontal: 12, paddingVertical: 2, gap: 0 }}>
      {([
        ['相册', ImagePlus, photos],
        ['图片', Images, images],
        ['文件', FileText, files],
      ] as const).map(([label, Icon, action], index) => <Pressable key={label} accessibilityRole="button" onPress={() => afterClose(action)}
        style={[s.row, { minHeight: 52 }, index > 0 && { borderTopWidth: StyleSheet.hairlineWidth, borderColor: edge }]}>
        <TintIcon background="#f1f2f3"><Icon color={ink} size={20} strokeWidth={1.8} /></TintIcon>
        <Text style={s.body}>{t(label)}</Text>
      </Pressable>)}
    </Panel>
  </SheetScroll>}</Sheet>
}

export const composerStyles = StyleSheet.create({
  shell: { gap: 7, paddingHorizontal: 14, paddingBottom: 1, alignSelf: 'center', width: '100%', maxWidth: 760 },
  composer: { backgroundColor: glass, borderRadius: 26, padding: 8, gap: 3, borderWidth: StyleSheet.hairlineWidth, borderColor: '#d1d4d8', boxShadow: '0 4px 18px rgba(23,25,28,0.045)' },
  input: { minHeight: 42, maxHeight: 124, fontSize: 16, lineHeight: 22, color: ink, paddingHorizontal: 10, paddingVertical: 8 },
  toolbar: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  toolButton: { backgroundColor: 'rgba(255,255,255,0.69)' },
  send: { backgroundColor: accent },
  draftRail: { flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 10, borderRadius: 17, borderWidth: 1, borderColor: '#fff', backgroundColor: glass },
  chip: { flexDirection: 'row', alignItems: 'center', maxWidth: 166, borderRadius: 13, paddingLeft: 8, gap: 5, backgroundColor: '#f1f2f3' },
  chipName: { flexShrink: 1, color: ink, fontSize: 12 },
})
