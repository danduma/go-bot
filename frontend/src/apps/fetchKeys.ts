import { appPath, type AppRequest } from './bridge.ts'
import type { FetchPermission } from './fetchPermissions.ts'

/** The value goes to the Host only. No answer contains it, nor the names of the stored keys. */
export type FetchKeyInput = { name: string; address: string; header: string; value: string }
type Addresses = { addresses: FetchPermission[] }

function keyPath(appId: string, name: string) {
  // The Host's own rule. Checked here too, because a URL with the name ".." leads to the app itself.
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$/.test(name)) throw Object.assign(Error('invalid_key_name'), { status: 400 })
  return appPath(appId) + '/fetch-keys/' + name
}

/** Stores a key or replaces the one with that name. Answers with the addresses that now have one. */
export async function saveFetchKey(request: AppRequest, appId: string, key: FetchKeyInput) {
  return (await request<Addresses>(keyPath(appId, key.name.trim()), {
    method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ address: key.address.trim(), header: key.header.trim(), value: key.value.trim() }),
  })).addresses
}
export async function deleteFetchKey(request: AppRequest, appId: string, name: string) {
  return (await request<Addresses>(keyPath(appId, name.trim()), { method: 'DELETE' })).addresses
}

type Copy = { hint: string; name: string; address: string; header: string; value: string; save: string; remove: string; saved: string; removed: string; invalid: string; unknown: string; failed: string }
const copy: Record<string, Copy> = {
  en: { hint: 'Kami never shows a stored key again. To replace or remove one, enter its name.', name: 'Key name in the app', address: 'Address', header: 'Header', value: 'Header value', save: 'Save key', remove: 'Remove key', saved: 'Key saved.', removed: 'Key removed.', invalid: 'Check the fields. The name may have letters, digits, dots, dashes and underscores. The address has no path, such as https://api.example.com.', unknown: 'This app has no key with that name.', failed: 'Could not change the key. Please retry.' },
  'zh-CN': { hint: 'Kami 不会再次显示已存的密钥。要替换或移除，请输入其名称。', name: '应用中的密钥名称', address: '地址', header: '请求头', value: '请求头的值', save: '保存密钥', remove: '移除密钥', saved: '密钥已保存。', removed: '密钥已移除。', invalid: '请检查各项内容。名称可包含字母、数字、点、短横线和下划线。地址不含路径，例如 https://api.example.com。', unknown: '此应用没有该名称的密钥。', failed: '无法更改密钥，请重试。' },
  'zh-TW': { hint: 'Kami 不會再次顯示已存的金鑰。要取代或移除，請輸入其名稱。', name: '應用程式中的金鑰名稱', address: '位址', header: '請求標頭', value: '標頭的值', save: '儲存金鑰', remove: '移除金鑰', saved: '金鑰已儲存。', removed: '金鑰已移除。', invalid: '請檢查各欄位。名稱可包含字母、數字、點、連字號和底線。位址不含路徑，例如 https://api.example.com。', unknown: '此應用程式沒有該名稱的金鑰。', failed: '無法變更金鑰，請重試。' },
  es: { hint: 'Kami no vuelve a mostrar una clave guardada. Para cambiarla o quitarla, escribe su nombre.', name: 'Nombre de la clave en la app', address: 'Dirección', header: 'Cabecera', value: 'Valor de la cabecera', save: 'Guardar clave', remove: 'Quitar clave', saved: 'Clave guardada.', removed: 'Clave quitada.', invalid: 'Revisa los campos. El nombre puede tener letras sin tilde, números, puntos, guiones y guiones bajos. La dirección no lleva ruta, por ejemplo https://api.example.com.', unknown: 'Esta app no tiene ninguna clave con ese nombre.', failed: 'No se pudo cambiar la clave. Inténtalo de nuevo.' },
  ja: { hint: '保存したキーは二度と表示されません。変更や削除をするには、その名前を入力してください。', name: 'アプリでのキーの名前', address: 'アドレス', header: 'ヘッダー', value: 'ヘッダーの値', save: 'キーを保存', remove: 'キーを削除', saved: 'キーを保存しました。', removed: 'キーを削除しました。', invalid: '入力内容を確認してください。名前には英数字、ドット、ハイフン、アンダースコアを使えます。アドレスは https://api.example.com のようにパスなしで入力します。', unknown: 'このアプリにその名前のキーはありません。', failed: 'キーを変更できませんでした。もう一度お試しください。' },
  'pt-BR': { hint: 'O Kami não mostra de novo uma chave salva. Para trocar ou remover, digite o nome dela.', name: 'Nome da chave no app', address: 'Endereço', header: 'Cabeçalho', value: 'Valor do cabeçalho', save: 'Salvar chave', remove: 'Remover chave', saved: 'Chave salva.', removed: 'Chave removida.', invalid: 'Confira os campos. O nome pode ter letras sem acento, números, pontos, hifens e sublinhados. O endereço não tem caminho, por exemplo https://api.example.com.', unknown: 'Este app não tem uma chave com esse nome.', failed: 'Não foi possível alterar a chave. Tente de novo.' },
  fr: { hint: "Kami n'affiche plus jamais une clé enregistrée. Pour la remplacer ou la supprimer, saisissez son nom.", name: "Nom de la clé dans l'app", address: 'Adresse', header: 'En-tête', value: "Valeur de l'en-tête", save: 'Enregistrer la clé', remove: 'Supprimer la clé', saved: 'Clé enregistrée.', removed: 'Clé supprimée.', invalid: "Vérifiez les champs. Le nom peut contenir des lettres sans accent, des chiffres, des points, des tirets et des tirets bas. L'adresse n'a pas de chemin, par exemple https://api.example.com.", unknown: "Cette app n'a pas de clé de ce nom.", failed: 'Impossible de modifier la clé. Veuillez réessayer.' },
  de: { hint: 'Kami zeigt einen gespeicherten Schlüssel nie wieder an. Zum Ersetzen oder Entfernen den Namen eingeben.', name: 'Name des Schlüssels in der App', address: 'Adresse', header: 'Header', value: 'Wert des Headers', save: 'Schlüssel speichern', remove: 'Schlüssel entfernen', saved: 'Schlüssel gespeichert.', removed: 'Schlüssel entfernt.', invalid: 'Bitte die Felder prüfen. Der Name darf Buchstaben ohne Umlaute, Ziffern, Punkte, Binde- und Unterstriche haben. Die Adresse hat keinen Pfad, etwa https://api.example.com.', unknown: 'Diese App hat keinen Schlüssel mit diesem Namen.', failed: 'Der Schlüssel konnte nicht geändert werden. Bitte erneut versuchen.' },
  ko: { hint: '저장된 키는 다시 표시되지 않습니다. 바꾸거나 제거하려면 이름을 입력하세요.', name: '앱에서 쓰는 키 이름', address: '주소', header: '헤더', value: '헤더 값', save: '키 저장', remove: '키 제거', saved: '키를 저장했습니다.', removed: '키를 제거했습니다.', invalid: '입력 내용을 확인하세요. 이름에는 영문자, 숫자, 점, 하이픈, 밑줄을 쓸 수 있습니다. 주소는 https://api.example.com처럼 경로 없이 입력합니다.', unknown: '이 앱에는 그 이름의 키가 없습니다.', failed: '키를 변경하지 못했습니다. 다시 시도하세요.' },
}
export function fetchKeyCopy(language: string) { return copy[language] ?? copy.en }

export function fetchKeyProblem(error: unknown, language: string) {
  const text = fetchKeyCopy(language), status = (error as { status?: number } | null)?.status
  return status === 400 ? text.invalid : status === 404 ? text.unknown : text.failed
}
