// Shared copy keeps the native and web connection flow in the same nine languages.
const en = [
  'New connections can only read. You can allow changes in Settings.',
  'Your task will continue after sign-in, even if you close Kami.',
  'Continuing your task…',
  'Your task has continued.',
  'Check this step',
  'Google project',
  'Create a Google Cloud project. Enable the Gmail, Calendar, Drive, Docs, Sheets and Slides APIs.',
  'Personal mode',
  'In Google Auth Platform, choose Personal mode. Use the Google account that created this app.',
  'Google client',
  'Create a Desktop app OAuth client. Enter its client ID and secret. Sign-in returns to the address below.',
] as const
const words: Record<string, readonly string[]> = {
  en,
  'zh-CN': ['新连接只能读取。你可以在设置中允许更改。', '登录后，你的任务会继续，即使你关闭了 Kami。', '正在继续你的任务…', '你的任务已继续。', '检查此步骤', 'Google 项目', '创建 Google Cloud 项目。启用 Gmail、Calendar、Drive、Docs、Sheets 和 Slides API。', '个人模式', '在 Google Auth Platform 中选择个人模式。使用创建此应用的 Google 账号。', 'Google 客户端', '创建桌面应用 OAuth 客户端。输入客户端 ID 和密钥。登录后会返回下方地址。'],
  'zh-TW': ['新連線只能讀取。你可以在設定中允許變更。', '登入後，你的任務會繼續，即使你關閉了 Kami。', '正在繼續你的任務…', '你的任務已繼續。', '檢查此步驟', 'Google 專案', '建立 Google Cloud 專案。啟用 Gmail、Calendar、Drive、Docs、Sheets 和 Slides API。', '個人模式', '在 Google Auth Platform 中選擇個人模式。使用建立此應用程式的 Google 帳戶。', 'Google 用戶端', '建立桌面應用程式 OAuth 用戶端。輸入用戶端 ID 和密鑰。登入後會返回下方網址。'],
  es: ['Las conexiones nuevas solo pueden leer. Puedes permitir cambios en Ajustes.', 'Tu tarea continuará tras iniciar sesión, aunque cierres Kami.', 'Continuando tu tarea…', 'Tu tarea ha continuado.', 'Comprobar este paso', 'Proyecto de Google', 'Crea un proyecto de Google Cloud. Activa las API de Gmail, Calendar, Drive, Docs, Sheets y Slides.', 'Modo Personal', 'En Google Auth Platform, elige el modo Personal. Usa la cuenta de Google que creó esta aplicación.', 'Cliente de Google', 'Crea un cliente OAuth de aplicación de escritorio. Introduce su ID y secreto. El inicio de sesión vuelve a la dirección de abajo.'],
  ja: ['新しい接続は読み取り専用です。設定で変更を許可できます。', 'ログイン後、Kami を閉じてもタスクは続行されます。', 'タスクを続行しています…', 'タスクが続行されました。', 'この手順を確認', 'Google プロジェクト', 'Google Cloud プロジェクトを作成し、Gmail、Calendar、Drive、Docs、Sheets、Slides API を有効にしてください。', '個人モード', 'Google Auth Platform で個人モードを選択し、このアプリを作成した Google アカウントを使用してください。', 'Google クライアント', 'デスクトップアプリ用 OAuth クライアントを作成し、クライアント ID とシークレットを入力してください。ログイン後は下のアドレスに戻ります。'],
  'pt-BR': ['Novas conexões só podem ler. Você pode permitir alterações nas Configurações.', 'Sua tarefa continuará após o login, mesmo se você fechar o Kami.', 'Continuando sua tarefa…', 'Sua tarefa continuou.', 'Verificar esta etapa', 'Projeto do Google', 'Crie um projeto no Google Cloud. Ative as APIs Gmail, Calendar, Drive, Docs, Sheets e Slides.', 'Modo Pessoal', 'No Google Auth Platform, escolha o modo Pessoal. Use a conta Google que criou este aplicativo.', 'Cliente do Google', 'Crie um cliente OAuth de aplicativo para computador. Insira seu ID e segredo. O login retorna ao endereço abaixo.'],
  fr: ['Les nouvelles connexions peuvent seulement lire. Vous pouvez autoriser les modifications dans les réglages.', 'Votre tâche reprendra après la connexion, même si vous fermez Kami.', 'Reprise de votre tâche…', 'Votre tâche a repris.', 'Vérifier cette étape', 'Projet Google', 'Créez un projet Google Cloud. Activez les API Gmail, Calendar, Drive, Docs, Sheets et Slides.', 'Mode Personnel', 'Dans Google Auth Platform, choisissez le mode Personnel. Utilisez le compte Google qui a créé cette application.', 'Client Google', 'Créez un client OAuth pour application de bureau. Saisissez son identifiant et son secret. La connexion revient à l’adresse ci-dessous.'],
  de: ['Neue Verbindungen können nur lesen. Änderungen kannst du in den Einstellungen erlauben.', 'Deine Aufgabe wird nach der Anmeldung fortgesetzt, auch wenn du Kami schließt.', 'Deine Aufgabe wird fortgesetzt…', 'Deine Aufgabe wurde fortgesetzt.', 'Diesen Schritt prüfen', 'Google-Projekt', 'Erstelle ein Google Cloud-Projekt. Aktiviere die APIs für Gmail, Calendar, Drive, Docs, Sheets und Slides.', 'Persönlicher Modus', 'Wähle in Google Auth Platform den persönlichen Modus. Verwende das Google-Konto, mit dem diese App erstellt wurde.', 'Google-Client', 'Erstelle einen OAuth-Client für eine Desktop-App. Gib Client-ID und Clientschlüssel ein. Die Anmeldung führt zur Adresse unten zurück.'],
  ko: ['새 연결은 읽기만 가능합니다. 설정에서 변경을 허용할 수 있습니다.', '로그인하면 Kami를 닫아도 작업이 계속됩니다.', '작업을 계속하는 중…', '작업이 계속되었습니다.', '이 단계 확인', 'Google 프로젝트', 'Google Cloud 프로젝트를 만드세요. Gmail, Calendar, Drive, Docs, Sheets, Slides API를 사용 설정하세요.', '개인 모드', 'Google Auth Platform에서 개인 모드를 선택하세요. 이 앱을 만든 Google 계정을 사용하세요.', 'Google 클라이언트', '데스크톱 앱 OAuth 클라이언트를 만드세요. 클라이언트 ID와 보안 비밀을 입력하세요. 로그인 후 아래 주소로 돌아옵니다.'],
}
export function connectText(language: string, key: typeof en[number]) {
  return (words[language] ?? en)[en.indexOf(key)] ?? key
}
