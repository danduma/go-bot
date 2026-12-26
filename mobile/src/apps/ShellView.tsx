import { useEffect, useState, useSyncExternalStore } from 'react'
import { Linking, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native'
import { CalendarDays, Check, Ellipsis, Filter, Pencil, Plus, RefreshCw, Search, Settings, Share2 } from 'lucide-react-native'
import type { AppButtonIcon, AppDialog, AppShell } from '../../../frontend/src/apps/shell'
import { changeText } from '../../../frontend/src/apps/changeText'
import { shellText } from '../../../frontend/src/apps/shellText'
import { useLocale } from '../locale'
import { Button, IconButton, ink, muted, quiet, s } from '../ui'

const icons: Record<AppButtonIcon, typeof Plus> = { add: Plus, calendar: CalendarDays, check: Check, edit: Pencil, filter: Filter, more: Ellipsis, refresh: RefreshCw, search: Search, settings: Settings, share: Share2 }
export const useShell = (shell: AppShell) => useSyncExternalStore(shell.subscribe, shell.get)

/** The app's own buttons in Kami's title bar. */
export function ShellButtons({ shell, color, background }: { shell: AppShell; color: string; background?: string }) {
  return <>{useShell(shell).buttons.map(button => {
    const Icon = button.icon && icons[button.icon], style = { backgroundColor: background }
    return Icon ? <IconButton key={button.id} label={button.label} disabled={button.disabled} style={style} onPress={() => shell.press(button.id)}><Icon size={21} color={color} strokeWidth={1.7} /></IconButton>
      : <Pressable key={button.id} accessibilityRole="button" disabled={button.disabled} onPress={() => shell.press(button.id)} style={[styles.textButton, style, button.disabled && s.disabled]}>
        <Text numberOfLines={1} style={{ color, fontSize: 15, fontWeight: '500' }}>{button.label}</Text>
      </Pressable>
  })}</>
}

/** What Kami draws over an app's page, and only over it. No system window, so Kami's Back button stays in reach. */
export function ShellView({ shell, title, restart }: { shell: AppShell; title: string; restart: () => void }) {
  const { ready, dialog, message, problem, waiting } = useShell(shell), { language } = useLocale()
  const [details, setDetails] = useState(false)
  useEffect(() => {
    if (!message) return
    const timer = setTimeout(() => shell.clear('message'), 5000)
    return () => clearTimeout(timer)
  }, [message, shell])
  useEffect(() => { setDetails(false) }, [problem])
  return <>
    {!ready && !problem && <View accessibilityLiveRegion="polite" style={[StyleSheet.absoluteFill, styles.launch]}>
      <Text style={styles.launchTitle}>{title}</Text><Text style={styles.note}>{shellText(language, 'starting')}</Text>
    </View>}
    <View pointerEvents="box-none" style={styles.notices}>
      {message && <View key={message.id} accessibilityLiveRegion="polite" style={styles.notice}><Text style={styles.text}>{message.text}</Text></View>}
      {waiting && <View accessibilityLiveRegion="polite" style={styles.notice}><Text style={styles.text}>{shellText(language, 'waiting')}</Text><Button label={shellText(language, 'close')} onPress={() => shell.clear('waiting')} /></View>}
      {problem && <View accessibilityRole="alert" style={styles.notice}>
        <Text style={styles.text}>{shellText(language, 'problem')}</Text>
        {details && <ScrollView style={{ maxHeight: 140 }}><Text selectable style={styles.note}>{problem.message}</Text></ScrollView>}
        <View style={styles.row}>
          {shell.fix && <Button primary label={changeText(language, 'fix')} onPress={shell.fix} />}
          {shell.undo && <Button label={changeText(language, 'undo')} onPress={shell.undo} />}
          <Button label={shellText(language, 'details')} onPress={() => setDetails(open => !open)} />
          <Button label={shellText(language, 'restart')} onPress={restart} />
          <Button label={shellText(language, 'close')} onPress={() => shell.clear('problem')} />
        </View>
      </View>}
    </View>
    {dialog && <Dialog key={dialog.id} shell={shell} dialog={dialog} app={title} />}
  </>
}

function Dialog({ shell, dialog, app }: { shell: AppShell; dialog: AppDialog; app: string }) {
  const { language } = useLocale(), [value, setValue] = useState(dialog.value)
  const label = (key: Parameters<typeof shellText>[1]) => shellText(language, key, app)
  const close = () => shell.answer(dialog.id)
  const opening = dialog.kind === 'open', title = opening ? label('openLink') : dialog.title
  function accept() {
    if (opening) void Linking.openURL(dialog.text).catch(() => {})
    shell.answer(dialog.id, dialog.kind === 'prompt' ? value : dialog.kind !== 'alert' || undefined)
  }
  return <View style={[StyleSheet.absoluteFill, styles.layer]}>
    <Pressable accessibilityLabel={label('close')} onPress={close} style={StyleSheet.absoluteFill} />
    <View accessibilityViewIsModal style={styles.dialog}>
      <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ gap: 10 }}>
        <Text style={styles.asks}>{label('asks')}</Text>
        {!!title && <Text accessibilityRole="header" style={styles.title}>{title}</Text>}
        {!!dialog.text && <Text style={styles.note}>{dialog.text}</Text>}
        {dialog.kind === 'prompt' && <TextInput autoFocus accessibilityLabel={title} value={value} onChangeText={setValue} placeholder={dialog.placeholder} placeholderTextColor={quiet} onSubmitEditing={accept} style={s.field} />}
        {dialog.items.map(item => <Button key={item.id} label={item.label} dangerTone={item.danger} onPress={() => shell.answer(dialog.id, item.id)} />)}
        <View style={styles.row}>
          {dialog.kind !== 'alert' && <Button label={dialog.cancel || label('cancel')} onPress={close} />}
          {dialog.kind !== 'sheet' && <Button primary={!dialog.danger} dangerTone={dialog.danger} label={dialog.confirm || label(opening ? 'open' : 'ok')} onPress={accept} />}
        </View>
      </ScrollView>
    </View>
  </View>
}

const styles = StyleSheet.create({
  textButton: { minHeight: 40, maxWidth: 120, justifyContent: 'center', paddingHorizontal: 12, borderRadius: 20 },
  launch: { alignItems: 'center', justifyContent: 'center', gap: 6, padding: 24, backgroundColor: '#fff' },
  launchTitle: { color: ink, fontSize: 19, fontWeight: '600', textAlign: 'center' },
  notices: { position: 'absolute', left: 14, right: 14, bottom: 14, gap: 8 },
  notice: { gap: 8, padding: 14, borderRadius: 16, borderWidth: StyleSheet.hairlineWidth, borderColor: '#e9eaec', backgroundColor: '#fff' },
  text: { color: ink, fontSize: 15, lineHeight: 21 },
  note: { color: muted, fontSize: 15, lineHeight: 22 },
  row: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'flex-end', gap: 8 },
  layer: { alignItems: 'center', justifyContent: 'center', padding: 18, backgroundColor: 'rgba(0,0,0,0.28)' },
  dialog: { width: '100%', maxWidth: 420, maxHeight: '100%', flexShrink: 1, padding: 20, borderRadius: 22, backgroundColor: '#fff' },
  asks: { color: muted, fontSize: 13 },
  title: { color: ink, fontSize: 18, lineHeight: 25, fontWeight: '600' },
})
