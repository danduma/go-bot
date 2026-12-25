// Kept with the records UI so this lane does not edit the shared dictionaries.
const copy: Record<string, [string, string, string, string, string]> = {
  en: ['Saved on this device, waiting to sync.', 'Could not sync saved records.', 'Waiting for your approval in chat.', 'Retry', 'Discard refused changes'],
  'zh-CN': ['已保存在此设备上，等待同步。', '无法同步已保存的记录。', '等待你在聊天中批准。', '重试', '放弃被拒绝的更改'],
  'zh-TW': ['已儲存在此裝置上，等待同步。', '無法同步已儲存的記錄。', '等待你在聊天中核准。', '重試', '捨棄遭拒絕的變更'],
  es: ['Guardado en este dispositivo, pendiente de sincronizar.', 'No se pudieron sincronizar los registros guardados.', 'Esperando tu aprobación en el chat.', 'Reintentar', 'Descartar cambios rechazados'],
  ja: ['この端末に保存済みです。同期待ちです。', '保存した記録を同期できませんでした。', 'チャットでの承認を待っています。', '再試行', '拒否された変更を破棄'],
  'pt-BR': ['Salvo neste dispositivo, aguardando sincronização.', 'Não foi possível sincronizar os registros salvos.', 'Aguardando sua aprovação no chat.', 'Tentar novamente', 'Descartar alterações recusadas'],
  fr: ['Enregistré sur cet appareil, en attente de synchronisation.', 'Impossible de synchroniser les données enregistrées.', 'En attente de votre accord dans la conversation.', 'Réessayer', 'Abandonner les modifications refusées'],
  de: ['Auf diesem Gerät gespeichert, wartet auf Synchronisierung.', 'Gespeicherte Einträge konnten nicht synchronisiert werden.', 'Wartet auf deine Zustimmung im Chat.', 'Erneut versuchen', 'Abgelehnte Änderungen verwerfen'],
  ko: ['이 기기에 저장했으며 동기화를 기다리고 있습니다.', '저장된 기록을 동기화하지 못했습니다.', '채팅에서 승인을 기다리고 있습니다.', '다시 시도', '거부된 변경 사항 버리기'],
}
export function recordStatusCopy(language: string) { return copy[language] ?? copy.en }
