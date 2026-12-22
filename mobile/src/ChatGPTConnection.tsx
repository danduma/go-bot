import { useEffect, useMemo, useState } from 'react'
import { Alert, Text, View } from 'react-native'
import { MoreHorizontal } from 'lucide-react-native'
import type { ModelEndpoint } from '../../frontend/src/api/controller'
import { chatGPTModelSelection, chatGPTStatuses, saveChatGPT, type ModelRequest } from '../../frontend/src/settings/modelOAuth'
import { useModelAuthorization } from '../../frontend/src/settings/useModelAuthorization'
import { useChatGPTModels } from '../../frontend/src/settings/useChatGPTModels'
import { AuthorizationProgress } from './extensions/Authorizations'
import { Choice } from './extensions/Choice'
import { Controller } from './api'
import { effortNames, efforts, type ReasoningEffort } from '../../frontend/src/settings/effort'
import { useLocale } from './locale'
import { Button, Field, Hint, IconButton, Panel, muted, s } from './ui'

export function ChatGPTConnection({ api, id, endpoint, isDefault, defaultEffort = 'medium', hasMultipleConnections, onChange, onRemove, onDefault }: {
  api: Controller; id: string; endpoint: ModelEndpoint; isDefault: boolean; defaultEffort?: ReasoningEffort; hasMultipleConnections: boolean
  onChange: () => void; onRemove: () => void; onDefault: () => void
}) {
  const { t } = useLocale()
  const send = useMemo<ModelRequest>(() => (path, options) => api.request(path, options), [api])
  const state = useModelAuthorization(send, onChange), entry = state.entries.find(entry => entry.key === id)
  const connected = endpoint.connectionStatus === 'connected'
  const catalog = useChatGPTModels(send, id, connected, onChange)
  const [error, setError] = useState(''), [saving, setSaving] = useState(false)
  const [name, setName] = useState(endpoint.name), [renaming, setRenaming] = useState(false)
  const busy = state.busy || saving, selected = endpoint.models[0] ?? ''
  useEffect(() => { setName(endpoint.name) }, [endpoint.name])
  async function save(value: Parameters<typeof saveChatGPT>[2]) {
    setSaving(true); setError('')
    try { await saveChatGPT(send, id, value); setRenaming(false); onChange() }
    catch { setError('Could not save the ChatGPT connection. Try again.') }
    finally { setSaving(false) }
  }
  if (state.attempt) return <Panel><Text style={[s.body, { fontWeight: '600' }]}>{endpoint.name}</Text><Button label={t('返回')} onPress={state.close} /><AuthorizationProgress state={state} model /></Panel>
  return <Panel>
    <View style={s.row}>
      <Text style={[s.body, { flex: 1, fontWeight: '600' }]}>{endpoint.name}</Text>
      {isDefault && <Text style={s.caption}>{t('默认')}</Text>}
      <IconButton label={t('More options')} disabled={busy} onPress={() => Alert.alert(endpoint.name, '', [
        { text: t('编辑'), onPress: () => setRenaming(true) },
        { text: t('删除端点'), style: 'destructive', onPress: onRemove },
        { text: t('取消'), style: 'cancel' },
      ])}><MoreHorizontal color={muted} size={20} /></IconButton>
    </View>
    <Hint>{t('ChatGPT plan')} · {t(chatGPTStatuses[endpoint.connectionStatus ?? 'not_connected'])}{endpoint.accountLabel ? ' · ' + endpoint.accountLabel : ''}</Hint>
    {renaming && <>
      <Field label={t('名称')} value={name} maxLength={128} autoFocus onChangeText={setName} />
      <View style={s.row}><Button label={t('保存')} busy={saving} disabled={!name.trim() || state.busy} onPress={() => { void save({ name: name.trim() }) }} /><Button label={t('取消')} disabled={saving} onPress={() => { setName(endpoint.name); setRenaming(false) }} /></View>
    </>}
    {connected && <>
      <Choice label="Choose a ChatGPT model" value={selected} disabled={busy || catalog.loading || !catalog.models.length} options={[
        ...(selected && !catalog.models.some(model => model.slug === selected) ? [{ value: selected, label: selected }] : []),
        ...catalog.models.map(model => ({ value: model.slug, label: model.display_name || model.slug })),
      ]} onChange={slug => { void save({ models: chatGPTModelSelection(slug, catalog.models) }) }} />
      <Choice label="Default effort" value={endpoint.reasoningEffort || defaultEffort} disabled={busy} options={efforts.map(value => ({ value, label: t(effortNames[value]) }))} onChange={value => { void save({ reasoningEffort: value }) }} />
      {catalog.loading && <Hint>{t('Loading…')}</Hint>}
      {catalog.error && <><Hint error>{t(catalog.error)}</Hint><Button label={t('Retry')} disabled={busy || catalog.loading} onPress={catalog.retry} /></>}
    </>}
    {connected && !endpoint.planUsageNoticeAcknowledged && <><Hint>{t("You're using your ChatGPT plan. Manage its usage in ChatGPT settings.")}</Hint><Button label={t('Got it')} busy={busy} onPress={() => { void save({ planUsageNoticeAcknowledged: true }) }} /></>}
    {!connected && <Button primary label={t(entry?.inFlight ? 'Continue authorization' : endpoint.connectionStatus === 'not_connected' || !endpoint.connectionStatus ? 'Continue with ChatGPT' : 'Reconnect')} busy={busy} onPress={() => { if (entry?.inFlight && entry.attemptId) void state.open(entry.attemptId); else void state.start(id, 'chatgpt') }} />}
    {connected && hasMultipleConnections && !!selected && !isDefault && <Button label={t('设为默认端点')} disabled={busy} onPress={onDefault} />}
    <Hint error>{error || state.error ? t(error || state.error) : undefined}</Hint>
  </Panel>
}
