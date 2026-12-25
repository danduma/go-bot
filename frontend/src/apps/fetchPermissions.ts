import { appPath, type AppRequest } from './bridge.ts'
export type FetchPermission = { address: string; allowChanges: boolean }
export async function fetchPermissions(request: AppRequest, appId: string): Promise<FetchPermission[]> {
  return (await request<{ addresses: FetchPermission[] }>(appPath(appId) + '/fetch-permissions')).addresses
}
export async function saveFetchPermission(request: AppRequest, appId: string, permission: FetchPermission) {
  await request(appPath(appId) + '/fetch-permissions', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(permission),
  })
}
const copy: Record<string, [string, string, string, string]> = {
  en: ['Stored keys', 'Allow changes without asking', 'Could not load or save permissions.', 'No stored-key addresses.'],
  'zh-CN': ['已存密钥', '允许更改，无需询问', '无法加载或保存权限。', '没有使用已存密钥的地址。'],
  'zh-TW': ['已存金鑰', '允許變更，無需詢問', '無法載入或儲存權限。', '沒有使用已存金鑰的位址。'],
  es: ['Claves guardadas', 'Permitir cambios sin preguntar', 'No se pudieron cargar o guardar los permisos.', 'No hay direcciones con claves guardadas.'],
  ja: ['保存済みキー', '確認せずに変更を許可', '権限を読み込み、保存できませんでした。', '保存済みキーのアドレスはありません。'],
  'pt-BR': ['Chaves salvas', 'Permitir alterações sem perguntar', 'Não foi possível carregar ou salvar as permissões.', 'Nenhum endereço com chave salva.'],
  fr: ['Clés enregistrées', 'Autoriser les modifications sans demander', 'Impossible de charger ou enregistrer les autorisations.', 'Aucune adresse avec une clé enregistrée.'],
  de: ['Gespeicherte Schlüssel', 'Änderungen ohne Nachfrage erlauben', 'Berechtigungen konnten nicht geladen oder gespeichert werden.', 'Keine Adressen mit gespeicherten Schlüsseln.'],
  ko: ['저장된 키', '묻지 않고 변경 허용', '권한을 불러오거나 저장하지 못했습니다.', '저장된 키를 쓰는 주소가 없습니다.'],
}
export function fetchPermissionCopy(language: string) { return copy[language] ?? copy.en }
