import { useEffect, useState } from 'react'
import { ActivityIndicator, BackHandler, Linking, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native'
import { ArrowLeft, BookOpen, CalendarCheck, ExternalLink, Gamepad2, Layers2, Map, Plus, RefreshCw, Search, Wallet } from 'lucide-react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { useAppCache } from '../../frontend/src/apps/cacheContext'
import { updateAvailable, installLabel, marketMatches, marketText, packageSize, type MarketEntry } from '../../frontend/src/apps/market'
import { useAppMarket } from '../../frontend/src/apps/useAppMarket'
import { Bell } from './agents/Bell'
import { useLocale } from './locale'
import { Hint, ink, line, muted } from './ui'

const icons = { wallet: Wallet, calendar: CalendarCheck, map: Map, gamepad: Gamepad2, layers: Layers2, book: BookOpen }
function MarketIcon({ entry }: { entry: MarketEntry }) {
  const Icon = entry.icon && Object.hasOwn(icons, entry.icon) ? icons[entry.icon as keyof typeof icons] : Layers2
  return <View style={s.appIcon}><Icon size={25} color={ink} strokeWidth={1.6} /></View>
}

export function AppMarket({ active, bottomInset, onExit }: { active: boolean; bottomInset: number; onExit: () => void }) {
  const { language, t } = useLocale(), inset = useSafeAreaInsets(), cache = useAppCache()
  const market = useAppMarket(cache.request, language, active), [query, setQuery] = useState(''), [selected, setSelected] = useState<string>()
  const entry = market.view?.catalog.find(e => e.id === selected)
  const entries = market.view?.catalog.filter(e => marketMatches(e, query, language)) ?? []
  useEffect(() => {
    if (!active) return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => {
      if (selected) setSelected(undefined)
      else onExit()
      return true
    })
    return () => listener.remove()
  }, [selected, onExit, active])

  const action = (e: MarketEntry) => {
    const installation = market.view?.installations[e.id], update = updateAvailable(e, installation), installed = !!installation && !update, op = market.view?.operations[e.id]
    const busy = market.submitting === e.id || !!op && op.state !== 'failed'
    const label = t(busy && !op ? 'Installing…' : installLabel(!!installation, op, update))
    const percent = op?.state === 'downloading' && op.total ? Math.min(100, Math.round(op.received * 100 / op.total)) : undefined
    return <Pressable accessibilityRole="button" accessibilityLabel={`${label}: ${marketText(e.name, language)}`}
      accessibilityState={{ disabled: installed || busy || !!market.submitting, busy }} disabled={installed || busy || !!market.submitting}
      onPress={() => void (update ? market.update(e.id) : market.install(e.id))} style={({ pressed }) => [s.action, pressed && s.pressed]}>
      {installed ? <Text style={s.status}>{t('Installed')}</Text> : busy ? <View style={s.progress}>
        <ActivityIndicator size="small" color={muted} /><Text accessibilityLiveRegion="polite" style={s.progressLabel}>{percent === undefined ? label : `${percent}%`}</Text>
      </View> : update ? <View style={s.update}><Text numberOfLines={1} style={s.updateLabel}>{label}</Text></View> : <View style={s.plus}><Plus size={22} strokeWidth={1.65} color={ink} /></View>}
    </Pressable>
  }
  const failure = (e: MarketEntry) => {
    const op = market.view?.operations[e.id]
    const installation = market.view?.installations[e.id], update = updateAvailable(e, installation)
    return op?.state === 'failed' && (!installation || update) ? <View style={s.installError}><Hint error>{t(op.error || (update ? 'App update failed. Please retry.' : 'App installation failed. Please retry.'))}</Hint></View> : null
  }

  return <View style={[s.page, { paddingTop: inset.top }]}>
    <View style={s.toolbar}>
      <View style={s.menuSpace} />
      {entry && <Pressable accessibilityRole="button" accessibilityLabel={t('Back')} onPress={() => setSelected(undefined)} style={s.icon}><ArrowLeft size={21} color={ink} strokeWidth={1.7} /></Pressable>}
      <Text accessibilityRole="header" style={s.toolbarTitle}>{t('App market')}</Text>
      <Pressable accessibilityRole="button" accessibilityLabel={t('Reload')} onPress={() => void market.refresh()} style={s.icon}><RefreshCw size={21} color={muted} strokeWidth={1.65} /></Pressable>
      <Bell />
    </View>
    <ScrollView testID="app-market-scroll" contentContainerStyle={[s.content, { paddingBottom: bottomInset + 24 }]} keyboardShouldPersistTaps="handled" keyboardDismissMode="on-drag">
      {(market.error || market.view?.catalogError) && <View style={s.feedback}><Hint error>{t(market.error || 'The app catalog is temporarily unavailable. Your installed apps are still available.')}</Hint><Pressable accessibilityRole="button" onPress={() => void market.refresh()} style={s.retry}><Text style={s.retryLabel}>{t('Retry')}</Text></Pressable></View>}
      {market.loading && !market.view && <ActivityIndicator style={s.loading} color={muted} />}
      {entry ? <>
        <View style={s.detailHead}><MarketIcon entry={entry} /><View style={s.copy}><Text accessibilityRole="header" style={s.detailTitle}>{marketText(entry.name, language)}</Text><Text style={s.summary}>{marketText(entry.summary, language)}</Text></View>{action(entry)}</View>
        {failure(entry)}
        <View style={s.descriptionBody}>{marketText(entry.description, language).split('\n').filter(Boolean).map((p, i) => <Text key={i} style={s.description}>{p}</Text>)}</View>
        <View style={s.facts}><Text style={s.fact}>{t('Maintainer')} · {entry.maintainer}</Text><Text style={s.fact}>{t('Download size')} · {packageSize(entry.size)}</Text><Text style={s.fact}>{t('License')} · {entry.license}</Text><Pressable accessibilityRole="link" onPress={() => void Linking.openURL(entry.sourceUrl)} style={s.source}><Text style={s.sourceLabel}>{t('Source')} · GitHub</Text><ExternalLink size={14} color={muted} /></Pressable></View>
      </> : <>
        <View style={s.search}><Search size={21} color={muted} strokeWidth={1.65} /><TextInput accessibilityLabel={t('Search the app market')} placeholder={t('Search apps')} value={query} onChangeText={setQuery} style={s.input} placeholderTextColor={muted} autoCorrect={false} returnKeyType="search" clearButtonMode="while-editing" /></View>
        <View style={s.list}>
          {entries.map((e, index) => <View key={e.id}>
            <View style={s.row}>
              <Pressable accessibilityRole="button" accessibilityLabel={marketText(e.name, language)} onPress={() => setSelected(e.id)} style={({ pressed }) => [s.identity, pressed && s.pressed]}>
                <MarketIcon entry={e} /><View style={s.copy}><Text numberOfLines={2} style={s.name}>{marketText(e.name, language)}</Text><Text numberOfLines={1} style={s.summary}>{marketText(e.summary, language)}</Text></View>
              </Pressable>
              {action(e)}
            </View>
            {failure(e)}
            {index < entries.length - 1 && <View style={s.separator} />}
          </View>)}
        </View>
        {market.view && !market.view.catalogError && !entries.length && <Hint>{t(market.view.catalog.length ? 'No matching apps.' : 'More apps are on the way.')}</Hint>}
      </>}
    </ScrollView>
  </View>
}

const s = StyleSheet.create({
  page: { flex: 1, backgroundColor: '#fff' },
  toolbar: { flexDirection: 'row', alignItems: 'center', minHeight: 64, paddingHorizontal: 16, paddingVertical: 10, gap: 10 },
  menuSpace: { width: 44 }, toolbarTitle: { flex: 1, color: ink, fontSize: 20, lineHeight: 28, fontWeight: '500', letterSpacing: -.4 },
  icon: { width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center' },
  content: { paddingHorizontal: 20, paddingTop: 10 },
  search: { minHeight: 46, borderRadius: 16, backgroundColor: '#eff0f2', paddingHorizontal: 15, flexDirection: 'row', alignItems: 'center', gap: 10 },
  input: { flex: 1, minWidth: 0, color: ink, fontSize: 16, paddingVertical: 12 }, list: { marginTop: 18 },
  row: { flexDirection: 'row', alignItems: 'center', minHeight: 78, gap: 8, paddingVertical: 12 },
  identity: { flex: 1, minWidth: 0, flexDirection: 'row', alignItems: 'center', gap: 12, borderRadius: 14 },
  appIcon: { width: 42, height: 42, borderRadius: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: line, backgroundColor: '#f6f6f7', alignItems: 'center', justifyContent: 'center' },
  copy: { flex: 1, minWidth: 0, gap: 3 }, name: { color: ink, fontSize: 16, lineHeight: 23, fontWeight: '500', letterSpacing: -.25 },
  summary: { color: muted, fontSize: 13, lineHeight: 20 }, separator: { marginLeft: 54, height: .5, backgroundColor: '#dcdfe3' },
  action: { minWidth: 44, minHeight: 44, maxWidth: 100, alignItems: 'center', justifyContent: 'center', borderRadius: 22 },
  plus: { width: 32, height: 32, borderRadius: 16, backgroundColor: '#eff0f2', alignItems: 'center', justifyContent: 'center' },
  update: { minHeight: 32, borderRadius: 16, paddingHorizontal: 12, justifyContent: 'center', backgroundColor: '#eff0f2' }, updateLabel: { color: ink, fontSize: 13, lineHeight: 20, fontWeight: '500' },
  status: { color: muted, fontSize: 13, lineHeight: 20 }, progress: { alignItems: 'center', gap: 3 }, progressLabel: { color: muted, fontSize: 11, lineHeight: 16 },
  pressed: { opacity: .6 }, installError: { marginLeft: 54, paddingBottom: 12 },
  detailHead: { flexDirection: 'row', alignItems: 'center', gap: 12, paddingVertical: 14 }, detailTitle: { color: ink, fontSize: 20, lineHeight: 28, fontWeight: '500' },
  descriptionBody: { gap: 12, paddingVertical: 20 }, description: { color: muted, fontSize: 14, lineHeight: 24 },
  facts: { borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: line, paddingTop: 20, gap: 12 }, fact: { color: muted, fontSize: 13, lineHeight: 20 },
  source: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 8 }, sourceLabel: { color: ink, fontSize: 13 },
  feedback: { padding: 14, borderWidth: StyleSheet.hairlineWidth, borderColor: line, borderRadius: 16, marginBottom: 18 }, retry: { minHeight: 44, justifyContent: 'center' }, retryLabel: { color: ink, fontSize: 14 }, loading: { marginVertical: 25 },
})
