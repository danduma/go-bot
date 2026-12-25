// Translate the Host's saved setup diagnostics at display time, including after reopening.
const en = [
  'refresh the current setup step',
  'confirm Personal mode in Google Auth Platform using the account that created the app; this is your confirmation, not API verification',
  'enter the project ID and a temporary Cloud access token from Google Cloud Shell (gcloud auth print-access-token)',
  'Google did not return an active project',
  'enable {api} in the selected Google project',
  'could not reach Google to check setup; retry with a current Cloud access token',
  'Google setup check returned HTTP {status}; check the project, Cloud token and Resource Manager/Service Usage permissions',
  'Google returned an unreadable setup response',
  'paste the downloaded Desktop app client JSON (installed), not a Web client',
  'the Desktop JSON must match the checked project, client ID and client secret',
] as const
const words: Record<string, readonly string[]> = {
  en,
  'zh-CN': [
    '请刷新当前设置步骤',
    '请使用创建应用的账号在 Google Auth Platform 中确认个人模式；这是你的确认，而非 API 验证',
    '请输入项目 ID 和 Google Cloud Shell 提供的临时 Cloud 访问令牌（gcloud auth print-access-token）',
    'Google 未返回有效的项目',
    '请在所选 Google 项目中启用 {api}',
    '无法连接 Google 检查设置；请使用当前有效的 Cloud 访问令牌重试',
    'Google 设置检查返回 HTTP {status}；请检查项目、Cloud 令牌以及 Resource Manager 和 Service Usage 权限',
    '无法读取 Google 返回的设置响应',
    '请粘贴下载的桌面应用客户端 JSON（installed），而非 Web 客户端',
    '桌面客户端 JSON 必须与已检查的项目、客户端 ID 和客户端密钥一致',
  ],
  'zh-TW': [
    '請重新整理目前的設定步驟',
    '請使用建立應用程式的帳戶在 Google Auth Platform 中確認個人模式；這是你的確認，而非 API 驗證',
    '請輸入專案 ID 和 Google Cloud Shell 提供的臨時 Cloud 存取權杖（gcloud auth print-access-token）',
    'Google 未傳回有效的專案',
    '請在所選 Google 專案中啟用 {api}',
    '無法連線至 Google 檢查設定；請使用目前有效的 Cloud 存取權杖重試',
    'Google 設定檢查傳回 HTTP {status}；請檢查專案、Cloud 權杖以及 Resource Manager 和 Service Usage 權限',
    '無法讀取 Google 傳回的設定回應',
    '請貼上下載的桌面應用程式用戶端 JSON（installed），而非 Web 用戶端',
    '桌面用戶端 JSON 必須與已檢查的專案、用戶端 ID 和用戶端密鑰一致',
  ],
  ja: [
    '現在の設定手順を再読み込みしてください',
    'アプリを作成したアカウントで Google Auth Platform の個人モードを確認してください。これはご自身の確認であり、API による検証ではありません',
    'プロジェクト ID と Google Cloud Shell の一時的な Cloud アクセストークン（gcloud auth print-access-token）を入力してください',
    'Google から有効なプロジェクトが返されませんでした',
    '選択した Google プロジェクトで {api} を有効にしてください',
    '設定確認のために Google に接続できませんでした。有効な Cloud アクセストークンで再試行してください',
    'Google の設定確認で HTTP {status} が返されました。プロジェクト、Cloud トークン、Resource Manager と Service Usage の権限を確認してください',
    'Google から返された設定の応答を読み取れませんでした',
    'Web クライアントではなく、ダウンロードしたデスクトップアプリのクライアント JSON（installed）を貼り付けてください',
    'デスクトップ JSON は確認済みのプロジェクト、クライアント ID、クライアントシークレットと一致する必要があります',
  ],
  es: [
    'Actualiza el paso de configuración actual',
    'Confirma el modo Personal en Google Auth Platform con la cuenta que creó la aplicación; es tu confirmación, no una verificación por API',
    'Introduce el ID del proyecto y un token temporal de acceso a Cloud de Google Cloud Shell (gcloud auth print-access-token)',
    'Google no devolvió un proyecto activo',
    'Activa {api} en el proyecto de Google seleccionado',
    'No se pudo contactar con Google para comprobar la configuración; reintenta con un token de acceso a Cloud vigente',
    'La comprobación de Google devolvió HTTP {status}; revisa el proyecto, el token de Cloud y los permisos de Resource Manager y Service Usage',
    'No se pudo leer la respuesta de configuración de Google',
    'Pega el JSON descargado del cliente de escritorio (installed), no de un cliente web',
    'El JSON de escritorio debe coincidir con el proyecto comprobado, el ID y el secreto del cliente',
  ],
  'pt-BR': [
    'Atualize a etapa de configuração atual',
    'Confirme o modo Pessoal no Google Auth Platform com a conta que criou o app; é sua confirmação, não uma verificação por API',
    'Insira o ID do projeto e um token temporário de acesso ao Cloud do Google Cloud Shell (gcloud auth print-access-token)',
    'O Google não retornou um projeto ativo',
    'Ative {api} no projeto do Google selecionado',
    'Não foi possível acessar o Google para verificar a configuração; tente novamente com um token de acesso ao Cloud válido',
    'A verificação do Google retornou HTTP {status}; confira o projeto, o token do Cloud e as permissões do Resource Manager e Service Usage',
    'Não foi possível ler a resposta de configuração do Google',
    'Cole o JSON baixado do cliente para computador (installed), não de um cliente Web',
    'O JSON para computador deve corresponder ao projeto verificado, ao ID e ao segredo do cliente',
  ],
  fr: [
    'Actualisez l’étape de configuration actuelle',
    'Confirmez le mode Personnel dans Google Auth Platform avec le compte ayant créé l’application ; il s’agit de votre confirmation, pas d’une vérification par API',
    'Saisissez l’ID du projet et un jeton temporaire d’accès Cloud de Google Cloud Shell (gcloud auth print-access-token)',
    'Google n’a pas renvoyé de projet actif',
    'Activez {api} dans le projet Google sélectionné',
    'Impossible de joindre Google pour vérifier la configuration ; réessayez avec un jeton d’accès Cloud valide',
    'La vérification Google a renvoyé HTTP {status} ; vérifiez le projet, le jeton Cloud et les autorisations Resource Manager et Service Usage',
    'Impossible de lire la réponse de configuration de Google',
    'Collez le JSON téléchargé du client de bureau (installed), pas celui d’un client Web',
    'Le JSON de bureau doit correspondre au projet vérifié, à l’identifiant et au secret du client',
  ],
  de: [
    'Lade den aktuellen Einrichtungsschritt neu',
    'Bestätige den persönlichen Modus in Google Auth Platform mit dem Erstellerkonto der App; dies ist deine Bestätigung, keine API-Verifizierung',
    'Gib die Projekt-ID und ein temporäres Cloud-Zugriffstoken aus Google Cloud Shell ein (gcloud auth print-access-token)',
    'Google hat kein aktives Projekt zurückgegeben',
    'Aktiviere {api} im ausgewählten Google-Projekt',
    'Google war zur Prüfung der Einrichtung nicht erreichbar; versuche es mit einem gültigen Cloud-Zugriffstoken erneut',
    'Die Google-Einrichtungsprüfung hat HTTP {status} zurückgegeben; prüfe Projekt, Cloud-Token sowie die Berechtigungen für Resource Manager und Service Usage',
    'Die Einrichtungsantwort von Google konnte nicht gelesen werden',
    'Füge die heruntergeladene Desktop-App-Client-JSON (installed) ein, keine Web-Client-JSON',
    'Die Desktop-JSON muss zum geprüften Projekt, zur Client-ID und zum Clientschlüssel passen',
  ],
  ko: [
    '현재 설정 단계를 새로고침하세요',
    '앱을 만든 계정으로 Google Auth Platform에서 개인 모드를 확인하세요. API 검증이 아닌 사용자의 확인입니다',
    '프로젝트 ID와 Google Cloud Shell의 임시 Cloud 액세스 토큰(gcloud auth print-access-token)을 입력하세요',
    'Google에서 활성 프로젝트를 반환하지 않았습니다',
    '선택한 Google 프로젝트에서 {api} 사용을 설정하세요',
    '설정을 확인하기 위해 Google에 연결할 수 없습니다. 유효한 Cloud 액세스 토큰으로 다시 시도하세요',
    'Google 설정 확인에서 HTTP {status}가 반환되었습니다. 프로젝트, Cloud 토큰, Resource Manager 및 Service Usage 권한을 확인하세요',
    'Google에서 반환한 설정 응답을 읽을 수 없습니다',
    '웹 클라이언트가 아닌 다운로드한 데스크톱 앱 클라이언트 JSON(installed)을 붙여 넣으세요',
    '데스크톱 JSON은 확인한 프로젝트, 클라이언트 ID 및 클라이언트 보안 비밀과 일치해야 합니다',
  ],
}

export function connectSetupError(language: string, error: string): string {
  let key = error, value = '', parameter = ''
  const api = /^enable (\S+) in the selected Google project$/.exec(error)
  const status = /^Google setup check returned HTTP (\d+); check the project, Cloud token and Resource Manager\/Service Usage permissions$/.exec(error)
  if (api) { key = en[4]; parameter = '{api}'; value = api[1] }
  else if (status) { key = en[6]; parameter = '{status}'; value = status[1] }
  const index = (en as readonly string[]).indexOf(key)
  if (index < 0) return error
  const translated = (words[language] ?? en)[index] ?? key
  return parameter ? translated.replace(parameter, value) : translated
}
