// Extra setup instructions and Host field labels shared by both clients.
export const setupNotes = {
  project: 'In Google Cloud Shell, run gcloud auth print-access-token. Paste the temporary token here so Kami can check the project and six enabled APIs. It is not saved.',
  personal: 'Google does not expose a supported check for Personal mode here. Confirm below after configuring it in the console. This records your confirmation, not API verification.',
  credentials: 'Paste the downloaded Desktop client JSON. Kami checks its project and type. Google authenticates the credentials during sign-in.',
  existing: 'Already have a Google Desktop client? Paste its downloaded JSON and go straight to sign-in. Otherwise, leave this empty and follow the steps below.',
} as const
const en = [
  'Google Cloud project ID', 'Temporary Cloud access token',
  'I configured Personal mode for this project with its creator account', 'Downloaded Desktop client JSON',
  ...Object.values(setupNotes),
] as const
const words: Record<string, readonly string[]> = {
  en,
  'zh-CN': ['Google Cloud 项目 ID', '临时 Cloud 访问令牌', '我已用创建者账号为此项目配置个人模式', '下载的桌面客户端 JSON',
    '在 Google Cloud Shell 中运行 gcloud auth print-access-token。将临时令牌粘贴到这里，让 Kami 检查项目及六个 API 是否启用。令牌不会保存。',
    'Google 未提供可在此处检查个人模式的受支持接口。请在控制台配置后勾选确认。这会记录你的确认，而不是 API 验证结果。',
    '粘贴下载的桌面客户端 JSON。Kami 会检查项目和类型。Google 会在登录时验证凭据。',
    '已有 Google 桌面客户端？粘贴下载的 JSON 即可直接登录。否则请留空，并按以下步骤操作。'],
  'zh-TW': ['Google Cloud 專案 ID', '臨時 Cloud 存取權杖', '我已用建立者帳戶為此專案設定個人模式', '下載的桌面用戶端 JSON',
    '在 Google Cloud Shell 中執行 gcloud auth print-access-token。將臨時權杖貼到這裡，讓 Kami 檢查專案及六個 API 是否啟用。權杖不會儲存。',
    'Google 未提供可在此處檢查個人模式的支援介面。請在控制台設定後勾選確認。這會記錄你的確認，而非 API 驗證結果。',
    '貼上下載的桌面用戶端 JSON。Kami 會檢查專案和類型。Google 會在登入時驗證憑證。',
    '已有 Google 桌面用戶端？貼上下載的 JSON 即可直接登入。否則請留空，並依照以下步驟操作。'],
  es: ['ID del proyecto de Google Cloud', 'Token temporal de acceso a Cloud', 'He configurado el modo Personal con la cuenta creadora del proyecto', 'JSON descargado del cliente de escritorio',
    'En Google Cloud Shell, ejecuta gcloud auth print-access-token. Pega el token temporal aquí para que Kami compruebe el proyecto y las seis API activadas. No se guarda.',
    'Google no ofrece aquí una comprobación compatible del modo Personal. Confirma abajo tras configurarlo en la consola. Se registra tu confirmación, no una verificación por API.',
    'Pega el JSON descargado del cliente de escritorio. Kami comprueba el proyecto y el tipo. Google autentica las credenciales al iniciar sesión.',
    '¿Ya tienes un cliente de escritorio de Google? Pega su JSON descargado y pasa directamente al inicio de sesión. Si no, deja esto vacío y sigue los pasos de abajo.'],
  ja: ['Google Cloud プロジェクト ID', '一時的な Cloud アクセストークン', '作成者のアカウントでこのプロジェクトを個人モードに設定しました', 'ダウンロードしたデスクトップクライアント JSON',
    'Google Cloud Shell で gcloud auth print-access-token を実行してください。一時トークンを貼り付けると、Kami がプロジェクトと6つの API の有効化を確認します。トークンは保存されません。',
    'Google はここで個人モードを確認できる対応 API を提供していません。コンソールで設定した後、下で確認してください。これはご自身の確認の記録であり、API による検証ではありません。',
    'ダウンロードしたデスクトップクライアント JSON を貼り付けてください。Kami はプロジェクトと種類を確認します。認証情報はログイン時に Google が認証します。',
    'Google のデスクトップクライアントをすでにお持ちですか？ダウンロードした JSON を貼り付けると、そのままログインに進めます。お持ちでない場合は空欄のまま、下の手順に従ってください。'],
  'pt-BR': ['ID do projeto do Google Cloud', 'Token temporário de acesso ao Cloud', 'Configurei o modo Pessoal com a conta criadora deste projeto', 'JSON baixado do cliente para computador',
    'No Google Cloud Shell, execute gcloud auth print-access-token. Cole o token temporário aqui para o Kami verificar o projeto e as seis APIs ativadas. Ele não é salvo.',
    'O Google não oferece aqui uma verificação compatível do modo Pessoal. Confirme abaixo após configurá-lo no console. Isso registra sua confirmação, não uma verificação por API.',
    'Cole o JSON baixado do cliente para computador. O Kami verifica o projeto e o tipo. O Google autentica as credenciais ao entrar.',
    'Já tem um cliente para computador do Google? Cole o JSON baixado e vá direto para o login. Caso contrário, deixe em branco e siga as etapas abaixo.'],
  fr: ['ID du projet Google Cloud', 'Jeton temporaire d’accès Cloud', 'J’ai configuré le mode Personnel avec le compte créateur du projet', 'JSON téléchargé du client de bureau',
    'Dans Google Cloud Shell, exécutez gcloud auth print-access-token. Collez le jeton temporaire ici pour que Kami vérifie le projet et les six API activées. Il n’est pas enregistré.',
    'Google ne propose pas ici de contrôle pris en charge du mode Personnel. Confirmez ci-dessous après sa configuration dans la console. Cela enregistre votre confirmation, pas une vérification par API.',
    'Collez le JSON téléchargé du client de bureau. Kami vérifie le projet et le type. Google authentifie les identifiants lors de la connexion.',
    'Vous avez déjà un client de bureau Google ? Collez son JSON téléchargé et passez directement à la connexion. Sinon, laissez ce champ vide et suivez les étapes ci-dessous.'],
  de: ['Google Cloud-Projekt-ID', 'Temporäres Cloud-Zugriffstoken', 'Ich habe den persönlichen Modus mit dem Erstellerkonto dieses Projekts eingerichtet', 'Heruntergeladene Desktop-Client-JSON',
    'Führe in Google Cloud Shell gcloud auth print-access-token aus. Füge das temporäre Token hier ein, damit Kami das Projekt und die sechs aktivierten APIs prüft. Es wird nicht gespeichert.',
    'Google bietet hier keine unterstützte Prüfung des persönlichen Modus. Bestätige unten nach der Einrichtung in der Konsole. Dies speichert deine Bestätigung, keine API-Verifizierung.',
    'Füge die heruntergeladene Desktop-Client-JSON ein. Kami prüft Projekt und Typ. Google authentifiziert die Zugangsdaten bei der Anmeldung.',
    'Hast du schon einen Google-Desktop-Client? Füge seine heruntergeladene JSON ein und gehe direkt zur Anmeldung. Lass das Feld sonst leer und folge den Schritten unten.'],
  ko: ['Google Cloud 프로젝트 ID', '임시 Cloud 액세스 토큰', '이 프로젝트 생성자 계정으로 개인 모드를 설정했습니다', '다운로드한 데스크톱 클라이언트 JSON',
    'Google Cloud Shell에서 gcloud auth print-access-token을 실행하세요. 임시 토큰을 붙여 넣으면 Kami가 프로젝트와 6개 API의 사용 설정을 확인합니다. 토큰은 저장되지 않습니다.',
    'Google은 여기서 개인 모드를 확인할 수 있는 지원 API를 제공하지 않습니다. 콘솔에서 설정한 후 아래에서 확인하세요. API 검증이 아닌 사용자의 확인으로 기록됩니다.',
    '다운로드한 데스크톱 클라이언트 JSON을 붙여 넣으세요. Kami가 프로젝트와 유형을 확인합니다. Google은 로그인할 때 자격 증명을 인증합니다.',
    '이미 Google 데스크톱 클라이언트가 있나요? 다운로드한 JSON을 붙여 넣으면 바로 로그인할 수 있습니다. 없다면 비워 두고 아래 단계를 따르세요.'],
}
export function connectSetupText(language: string, key: string) {
  const index = (en as readonly string[]).indexOf(key)
  return index < 0 ? key : (words[language] ?? en)[index] ?? key
}
