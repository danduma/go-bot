import { appPath, type AppRequest } from './bridge.ts'

export interface AppGrants {
  allowAsk: boolean
  allowJobs: boolean
  networkOrigins: string[]
  connections: string[]
  allowConnectionWrites: boolean
}
export interface AppGrantsView extends AppGrants {
  market: boolean
  declaredNetwork: string[]
  hasJobs: boolean
}
export type ConnectorSummary = { id: string; name: string; service: string; account?: string }

export function appGrants(request: AppRequest, appId: string): Promise<AppGrantsView> {
  return request(appPath(appId) + '/grants')
}
export function saveAppGrants(request: AppRequest, appId: string, grants: AppGrants): Promise<AppGrantsView> {
  const { allowAsk, allowJobs, networkOrigins, connections, allowConnectionWrites } = grants
  return request(appPath(appId) + '/grants', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ allowAsk, allowJobs, networkOrigins, connections, allowConnectionWrites }),
  })
}
export async function listAppConnectors(request: AppRequest): Promise<ConnectorSummary[]> {
  try { return (await request<{ connections: ConnectorSummary[] }>('/v1/connectors')).connections ?? [] }
  catch { return [] }
}

type Copy = {
  title: string; allowAsk: string; allowJobs: string; noJobs: string; network: string
  declaredNetwork: string; addedNetwork: string; add: string; remove: string; originPlaceholder: string
  connections: string; noConnections: string; allowConnectionWrites: string; failed: string; loading: string
}
const copy: Record<string, Copy> = {
  en: {
    title: 'Permissions', allowAsk: 'Allow AI (app.ask)', allowJobs: 'Allow background jobs', noJobs: 'This app has no background jobs.',
    network: 'Network access', declaredNetwork: 'From kami.json', addedNetwork: 'Added addresses', add: 'Add', remove: 'Remove', originPlaceholder: 'http://192.168.1.50:8123',
    connections: 'Connected accounts', noConnections: 'No connected accounts available.', allowConnectionWrites: 'Allow changes (asks in chat first)', failed: 'Could not load or save permissions.', loading: 'Loading…',
  },
  'zh-CN': {
    title: '权限', allowAsk: '允许使用 AI (app.ask)', allowJobs: '允许后台任务', noJobs: '此应用没有后台任务。',
    network: '网络访问', declaredNetwork: '来自 kami.json', addedNetwork: '添加的地址', add: '添加', remove: '移除', originPlaceholder: 'http://192.168.1.50:8123',
    connections: '已连接的账户', noConnections: '没有可用的已连接账户。', allowConnectionWrites: '允许更改（先在聊天中询问）', failed: '无法加载或保存权限。', loading: '加载中…',
  },
  'zh-TW': {
    title: '權限', allowAsk: '允許使用 AI (app.ask)', allowJobs: '允許背景工作', noJobs: '此應用程式沒有背景工作。',
    network: '網路存取', declaredNetwork: '來自 kami.json', addedNetwork: '新增的位址', add: '新增', remove: '移除', originPlaceholder: 'http://192.168.1.50:8123',
    connections: '已連線的帳戶', noConnections: '沒有可用的已連線帳戶。', allowConnectionWrites: '允許變更（先在聊天中詢問）', failed: '無法載入或儲存權限。', loading: '載入中…',
  },
  es: {
    title: 'Permisos', allowAsk: 'Permitir IA (app.ask)', allowJobs: 'Permitir tareas en segundo plano', noJobs: 'Esta app no tiene tareas en segundo plano.',
    network: 'Acceso a la red', declaredNetwork: 'De kami.json', addedNetwork: 'Direcciones añadidas', add: 'Añadir', remove: 'Quitar', originPlaceholder: 'http://192.168.1.50:8123',
    connections: 'Cuentas conectadas', noConnections: 'No hay cuentas conectadas disponibles.', allowConnectionWrites: 'Permitir cambios (pregunta primero en el chat)', failed: 'No se pudieron cargar o guardar los permisos.', loading: 'Cargando…',
  },
  ja: {
    title: '権限', allowAsk: 'AI を許可 (app.ask)', allowJobs: 'バックグラウンド処理を許可', noJobs: 'このアプリにはバックグラウンド処理がありません。',
    network: 'ネットワークアクセス', declaredNetwork: 'kami.json の設定', addedNetwork: '追加したアドレス', add: '追加', remove: '削除', originPlaceholder: 'http://192.168.1.50:8123',
    connections: '接続済みアカウント', noConnections: '利用できる接続済みアカウントはありません。', allowConnectionWrites: '変更を許可（先にチャットで確認）', failed: '権限を読み込み、保存できませんでした。', loading: '読み込み中…',
  },
  'pt-BR': {
    title: 'Permissões', allowAsk: 'Permitir IA (app.ask)', allowJobs: 'Permitir tarefas em segundo plano', noJobs: 'Este app não tem tarefas em segundo plano.',
    network: 'Acesso à rede', declaredNetwork: 'De kami.json', addedNetwork: 'Endereços adicionados', add: 'Adicionar', remove: 'Remover', originPlaceholder: 'http://192.168.1.50:8123',
    connections: 'Contas conectadas', noConnections: 'Nenhuma conta conectada disponível.', allowConnectionWrites: 'Permitir alterações (pergunta no chat primeiro)', failed: 'Não foi possível carregar ou salvar as permissões.', loading: 'Carregando…',
  },
  fr: {
    title: 'Autorisations', allowAsk: 'Autoriser l’IA (app.ask)', allowJobs: 'Autoriser les tâches en arrière-plan', noJobs: 'Cette app n’a pas de tâches en arrière-plan.',
    network: 'Accès au réseau', declaredNetwork: 'Depuis kami.json', addedNetwork: 'Adresses ajoutées', add: 'Ajouter', remove: 'Retirer', originPlaceholder: 'http://192.168.1.50:8123',
    connections: 'Comptes connectés', noConnections: 'Aucun compte connecté disponible.', allowConnectionWrites: 'Autoriser les modifications (demande dans le chat avant)', failed: 'Impossible de charger ou enregistrer les autorisations.', loading: 'Chargement…',
  },
  de: {
    title: 'Berechtigungen', allowAsk: 'KI erlauben (app.ask)', allowJobs: 'Hintergrundaufgaben erlauben', noJobs: 'Diese App hat keine Hintergrundaufgaben.',
    network: 'Netzwerkzugriff', declaredNetwork: 'Aus kami.json', addedNetwork: 'Hinzugefügte Adressen', add: 'Hinzufügen', remove: 'Entfernen', originPlaceholder: 'http://192.168.1.50:8123',
    connections: 'Verbundene Konten', noConnections: 'Keine verbundenen Konten verfügbar.', allowConnectionWrites: 'Änderungen erlauben (fragt zuerst im Chat)', failed: 'Berechtigungen konnten nicht geladen oder gespeichert werden.', loading: 'Wird geladen…',
  },
  ko: {
    title: '권한', allowAsk: 'AI 허용 (app.ask)', allowJobs: '백그라운드 작업 허용', noJobs: '이 앱에는 백그라운드 작업이 없습니다.',
    network: '네트워크 접근', declaredNetwork: 'kami.json의 주소', addedNetwork: '추가한 주소', add: '추가', remove: '제거', originPlaceholder: 'http://192.168.1.50:8123',
    connections: '연결된 계정', noConnections: '사용할 수 있는 연결된 계정이 없습니다.', allowConnectionWrites: '변경 허용 (먼저 채팅에서 확인)', failed: '권한을 불러오거나 저장하지 못했습니다.', loading: '불러오는 중…',
  },
}
export function appGrantsCopy(language: string): Copy { return copy[language] ?? copy.en }
