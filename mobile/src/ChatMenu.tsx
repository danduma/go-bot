import { useRef, useState, type ComponentRef } from 'react'
import { Keyboard, Modal, Platform, Pressable, StyleSheet, Text, useWindowDimensions, View } from 'react-native'
import { Cpu, Ellipsis, Folder, Puzzle, Shield } from 'lucide-react-native'
import { useLocale } from './locale'
import { edge, IconButton, ink, s } from './ui'

/** The settings of the open chat, with what is chosen now. */
export type ChatChoices = { model: string; permission: string; permissionDisabled: boolean }

export function ChatMenu({ onFiles, onPlugins, onModel, onPermission, choices }: { onFiles: () => void; onPlugins: () => void; onModel: () => void; onPermission: () => void; choices?: () => ChatChoices }) {
 const { t } = useLocale(), screen = useWindowDimensions(), anchor = useRef<ComponentRef<typeof View>>(null)
 const [position, setPosition] = useState<{ x: number; y: number }>()
 const chosen = position && choices?.()
 const pending = useRef<(() => void) | undefined>(undefined)
 const finish = () => { const action = pending.current; pending.current = undefined; action?.() }
 const choose = (action: () => void) => { pending.current = action; setPosition(undefined); if (Platform.OS !== 'ios') requestAnimationFrame(finish) }
 return <View ref={anchor} collapsable={false}>
  <IconButton label={t('Workspace menu')} accessibilityState={{ expanded: !!position }} onPress={() => { Keyboard.dismiss(); anchor.current?.measureInWindow((x, y, width, height) => setPosition({ x: Math.max(16, Math.min(x + width - 240, screen.width - 256)), y: Math.max(16, Math.min(y + height + 8, screen.height - 260)) })) }}><Ellipsis size={23} color={ink} strokeWidth={1.75} /></IconButton>
  <Modal visible={!!position} transparent animationType="none" onDismiss={finish} onRequestClose={() => setPosition(undefined)} supportedOrientations={['portrait', 'landscape']}>
   <Pressable accessibilityLabel={t('Close menu')} style={StyleSheet.absoluteFill} onPress={() => setPosition(undefined)} />
   {position && <View accessibilityViewIsModal style={[menu.surface, { top: position.y, left: position.x }]}>
    {chosen && <>
     <Pressable accessibilityRole="button" onPress={() => choose(onModel)} style={({ pressed }) => [menu.row, pressed && s.pressed]}><Cpu size={20} color={ink} strokeWidth={1.7} /><View style={menu.choice}><Text style={menu.label}>{t('模型')}</Text><Text numberOfLines={1} style={s.meta}>{chosen.model}</Text></View></Pressable>
     <View style={menu.divider} />
     <Pressable accessibilityRole="button" accessibilityState={{ disabled: chosen.permissionDisabled }} disabled={chosen.permissionDisabled} onPress={() => choose(onPermission)} style={({ pressed }) => [menu.row, (pressed || chosen.permissionDisabled) && s.pressed]}><Shield size={20} color={ink} strokeWidth={1.7} /><View style={menu.choice}><Text style={menu.label}>{t('当前会话权限')}</Text><Text numberOfLines={1} style={s.meta}>{chosen.permission}</Text></View></Pressable>
     <View style={menu.divider} />
    </>}
    <Pressable accessibilityRole="button" onPress={() => choose(onFiles)} style={({ pressed }) => [menu.row, pressed && s.pressed]}><Folder size={20} color={ink} strokeWidth={1.7} /><Text style={menu.label}>{t('文件系统')}</Text></Pressable>
    <View style={menu.divider} />
    <Pressable accessibilityRole="button" onPress={() => choose(onPlugins)} style={({ pressed }) => [menu.row, pressed && s.pressed]}><Puzzle size={20} color={ink} strokeWidth={1.7} /><Text style={menu.label}>{t('Plugin market')}</Text></Pressable>
   </View>}
  </Modal>
 </View>
}
const menu = StyleSheet.create({
 surface: { position: 'absolute', width: 240, padding: 7, borderRadius: 19, borderWidth: 1, borderColor: edge, backgroundColor: '#fffdfdfa', boxShadow: '0 10px 36px rgba(33,42,66,0.13)' },
 row: { minHeight: 49, paddingHorizontal: 13, flexDirection: 'row', alignItems: 'center', gap: 13, borderRadius: 12 },
 choice: { flex: 1, paddingVertical: 6 },
 label: { color: ink, fontSize: 15, fontWeight: '500' },
 divider: { height: StyleSheet.hairlineWidth, backgroundColor: edge, marginHorizontal: 12 },
})
