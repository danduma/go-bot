import { useEffect, useRef, useState } from 'react'
import { Linking, Pressable, StyleSheet, Text, View } from 'react-native'
import { Camera, CameraView } from 'expo-camera'
import * as Clipboard from 'expo-clipboard'
import { Keyboard as KeyboardIcon, Link2, QrCode } from 'lucide-react-native'
import { useLocale } from '../locale'
import { Button, Field, Hint, ink, muted, s, wash } from '../ui'
import { readPairing, type Pairing } from './pairing'
import { signInText, type SignInText } from './strings'

export type SignInMethod = 'scan' | 'string' | 'manual'
const methods = [{ id: 'scan', Icon: QrCode }, { id: 'string', Icon: Link2 }, { id: 'manual', Icon: KeyboardIcon }] as const

function useText() {
  const { language } = useLocale()
  return (key: SignInText) => signInText(language, key)
}

export function SignInTabs({ value, disabled, onChange }: { value: SignInMethod; disabled: boolean; onChange: (method: SignInMethod) => void }) {
  const text = useText()
  return <View accessibilityRole="tablist" accessibilityLabel={text('methods')} style={styles.tabs}>
    {methods.map(({ id, Icon }) => <Pressable key={id} accessibilityRole="tab" accessibilityLabel={text(id)} accessibilityState={{ selected: value === id, disabled }}
      disabled={disabled} onPress={() => onChange(id)} style={({ pressed }) => [styles.tab, value === id && styles.selected, pressed && s.pressed]}>
      <Icon size={19} color={value === id ? ink : muted} strokeWidth={1.9} />
      <Text numberOfLines={2} maxFontSizeMultiplier={1.3} style={[styles.tabLabel, value === id && { color: ink }]}>{text(id)}</Text>
    </Pressable>)}
  </View>
}

type FormProps = { busy: boolean; onPairing: (pairing: Pairing) => void; onEdit: () => void }

/** The camera is asked for and opened only after a tap, and closed again after one code. */
export function ScanForm({ busy, onPairing, onEdit }: FormProps) {
  const { t } = useLocale(), text = useText()
  const [scanning, setScanning] = useState(false)
  const [problem, setProblem] = useState<SignInText>()
  // The camera reports the same code many times a second, also before it has closed.
  const looking = useRef(false)
  useEffect(() => () => { looking.current = false }, [])
  function stop(next?: SignInText) {
    looking.current = false
    setScanning(false)
    setProblem(next)
  }
  async function start() {
    if (looking.current) return
    looking.current = true
    onEdit()
    setProblem(undefined)
    const answer = await Camera.requestCameraPermissionsAsync().catch(() => undefined)
    // The tab may have been left while the phone was asking.
    if (!looking.current) return
    if (answer?.granted) setScanning(true)
    else stop(answer ? 'cameraDenied' : 'cameraFailed')
  }
  function scanned(data: string) {
    if (!looking.current) return
    const pairing = readPairing(data)
    if (!pairing) { setProblem('notPairing'); return }
    stop()
    onPairing(pairing)
  }
  return <View style={styles.form}>
    <Text style={[s.hint, styles.centered]}>{text(scanning ? 'scanning' : 'scanHint')}</Text>
    {scanning && <View style={styles.camera}>
      <CameraView style={StyleSheet.absoluteFill} facing="back" barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
        onBarcodeScanned={({ data }) => scanned(data)} onMountError={() => stop('cameraFailed')} />
      <View pointerEvents="none" style={styles.frame} />
    </View>}
    <Hint error>{problem && text(problem)}</Hint>
    {scanning ? <Button label={t('Cancel')} onPress={() => stop()} />
      : <Button label={busy ? t('正在连接…') : text('startScan')} primary busy={busy} onPress={() => void start()}><QrCode color="white" size={18} /></Button>}
    {problem === 'cameraDenied' && <Button label={text('openSettings')} onPress={() => void Linking.openSettings()} />}
  </View>
}

export function StringForm({ busy, onPairing, onEdit }: FormProps) {
  const { t } = useLocale(), text = useText()
  const [value, setValue] = useState('')
  const [wrong, setWrong] = useState(false)
  function edit(next: string) { setValue(next); setWrong(false); onEdit() }
  async function paste() {
    const copied = await Clipboard.getStringAsync().catch(() => '')
    if (copied) edit(copied.trim())
  }
  function submit() {
    if (busy || !value.trim()) return
    const pairing = readPairing(value)
    setWrong(!pairing)
    if (pairing) onPairing(pairing)
  }
  return <View style={styles.form}>
    <View style={{ gap: 6 }}>
      <Field label={text('string')} autoCorrect={false} spellCheck={false} autoComplete="off" textContentType="none" importantForAutofill="no" editable={!busy} value={value}
        placeholder="kami-pair:v1:…" returnKeyType="go" onSubmitEditing={submit} onChangeText={edit} />
      <Text style={s.meta}>{text('stringHint')}</Text>
    </View>
    <Hint error>{wrong && text('notPairing')}</Hint>
    <Button label={t('Paste')} disabled={busy} onPress={() => void paste()} />
    <Button label={busy ? t('正在连接…') : text('connect')} primary busy={busy} disabled={!value.trim()} onPress={submit}><Link2 color="white" size={18} /></Button>
  </View>
}

const styles = StyleSheet.create({
  tabs: { flexDirection: 'row', gap: 2, padding: 4, borderRadius: 18, backgroundColor: wash },
  // Longer names take the room that shorter ones leave.
  tab: { flexGrow: 1, flexShrink: 1, minHeight: 54, paddingHorizontal: 6, paddingVertical: 6, gap: 3, borderRadius: 14, alignItems: 'center', justifyContent: 'center' },
  selected: { backgroundColor: '#fff' },
  tabLabel: { color: muted, fontSize: 12, lineHeight: 15, fontWeight: '600', textAlign: 'center' },
  form: { gap: 16 },
  centered: { textAlign: 'center' },
  // Written as hsl so that the dark theme leaves the colours over the picture alone.
  camera: { width: '100%', maxWidth: 320, aspectRatio: 1, alignSelf: 'center', borderRadius: 20, overflow: 'hidden', backgroundColor: 'hsl(0, 0%, 0%)' },
  frame: { position: 'absolute', left: '16%', right: '16%', top: '16%', bottom: '16%', borderRadius: 18, borderWidth: 3, borderColor: 'hsl(0, 0%, 100%)' },
})
