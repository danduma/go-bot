const { app, BrowserWindow, Menu, Tray, nativeImage, Notification, ipcMain, protocol, net, shell, session, powerMonitor, screen } = require('electron')
const fs = require('node:fs')
const { microphonePermission } = require('./voice-permission.cjs')
const path = require('node:path')
const { APP_ORIGIN, controllerURL, externalURL, gateway, mayRequest } = require('./gateway.cjs')
const { isLanguage, resolveLanguage, nativeText } = require('./locale.cjs')

// Installer lifecycle events must not create a window or launch an Agent.
const installerStartup = require('./installer.cjs').installerStartup()
if (process.env.KAMI_DESKTOP_USER_DATA) app.setPath('userData', path.resolve(process.env.KAMI_DESKTOP_USER_DATA))
protocol.registerSchemesAsPrivileged([{ scheme: 'kami', privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true, stream: true } }])

const oauth = require('./oauth-loopback.cjs').createLoopbackReceiver({ openExternal: url => shell.openExternal(url) })
let win, windowContents, tray, config = {}, quitting = false
let identity
let language = 'en'
const { menuTemplate, trayTemplate } = require('./menus.cjs')
let controller = 'http://127.0.0.1:8080'
const configFile = () => path.join(app.getPath('userData'), 'desktop.json')
async function loadConfig() {
  try { config = JSON.parse(fs.readFileSync(configFile(), 'utf8')) } catch { config = {} }
  // The installed client always targets the local Controller; the environment
  // override is used by isolated native integration tests. Old preferences expire.
  controller = controllerURL(process.env.KAMI_DESKTOP_CONTROLLER || 'http://127.0.0.1:8080')
  delete config.controller
  delete config.keepInTray
  const { computerName, desktopIdentity } = require('./client-identity.cjs')
  identity = desktopIdentity(await computerName())
  delete config.clientId
  language = resolveLanguage(app.getPreferredSystemLanguages(), config.language)
  persist()
}
function persist() {
  fs.mkdirSync(path.dirname(configFile()), { recursive: true })
  const temporary = configFile() + '.tmp'
  fs.writeFileSync(temporary, JSON.stringify(config, null, 2), { mode: 0o600 })
  fs.renameSync(temporary, configFile())
}
function show() { if (win) { if (win.isMinimized()) win.restore(); win.show(); win.focus() } }
function command(value) { show(); win?.webContents.send('desktop:command', value) }
function validSender(event) {
  if (event.sender !== win?.webContents || event.senderFrame !== win.webContents.mainFrame || !event.senderFrame.url.startsWith(APP_ORIGIN + '/')) throw new Error('Untrusted sender')
}
function handle(name, fn) { ipcMain.handle(name, async (event, ...args) => { validSender(event); return fn(...args) }) }
function openExternal(value) { const url = externalURL(value); if (url) void shell.openExternal(url) }

function syncTray() {
  if (process.platform === 'darwin') return // macOS restores the window from its Dock icon.
  if (!tray) {
    tray = new Tray(nativeImage.createFromPath(path.join(__dirname, '../dist/tray.png')).resize({ width: 18, height: 18 }))
    tray.setToolTip('Kami')
    tray.on('click', show)

  }
  tray.setContextMenu(Menu.buildFromTemplate(trayTemplate(language, show)))
}

function updateMenus() {
  Menu.setApplicationMenu(Menu.buildFromTemplate(menuTemplate(language, process.platform, () => command({ type: 'new-chat' }), () => openExternal('https://github.com/danduma/kami/releases'))))
  syncTray()
}

function setupIPC() {
  handle('desktop:oauth-open', (id, value) => oauth.open(id, value))
  handle('desktop:oauth-cancel', id => oauth.cancel(id))
  handle('desktop:language', value => {
    if (!isLanguage(value)) throw new Error('Invalid language')
    if (value !== language) { language = value; config.language = value; persist(); updateMenus() }
  })
  handle('desktop:configuration', () => ({ controller, version: app.getVersion(), identity, language }))
  const notifications = new Map()
  handle('desktop:notify', value => {
    if (!Notification.isSupported() || win.isFocused()) return false
    if (!value || !/^[\da-f-]{36}$/i.test(value.sessionId) || !['approval', 'question', 'completed'].includes(value.kind)) return false
    const key = value.sessionId + ':' + value.kind
    if (Date.now() - (notifications.get(key) || 0) < 30000) return false
    if (notifications.size > 200) notifications.clear()
    notifications.set(key, Date.now())
    const texts = { approval: 'A chat needs your approval', question: 'A chat has a question', completed: 'A reply is ready' }
    const notice = new Notification({ title: 'Kami', body: nativeText(language, texts[value.kind]) })
    notice.on('click', () => command({ type: 'navigate', path: '/chat/' + value.sessionId }))
    notice.show(); return true
  })
}

function createWindow() {
  const bounds = config.bounds
  const usableBounds = bounds && Number.isInteger(bounds.width) && Number.isInteger(bounds.height) && bounds.width >= 960 && bounds.height >= 680 &&
    Number.isInteger(bounds.x) && Number.isInteger(bounds.y) && screen.getAllDisplays().some(({ workArea: a }) => bounds.x + bounds.width > a.x + 80 && bounds.x < a.x + a.width - 80 && bounds.y + bounds.height > a.y + 80 && bounds.y < a.y + a.height - 80)
  win = new BrowserWindow({
    width: 1440, height: 960, minWidth: 960, minHeight: 680,
    ...(usableBounds ? bounds : {}),
    title: 'Kami', icon: path.join(__dirname, '../assets/icon.png'), backgroundColor: '#ffffff', show: false,
    ...(process.platform === 'darwin' ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 16, y: 12 } } : {}),
    webPreferences: { preload: path.join(__dirname, 'preload.cjs'), contextIsolation: true, nodeIntegration: false, sandbox: true, webSecurity: true, backgroundThrottling: false },
  })
  // Requests can still arrive while the app quits, after the window object is gone.
  windowContents = win.webContents.id
  win.on('closed', () => { win = undefined })
  win.webContents.on('render-process-gone', () => { void oauth.cancel() })
  win.webContents.on('did-start-navigation', (_event, _url, _inPlace, mainFrame) => { if (mainFrame) void oauth.cancel() })
  win.webContents.setWindowOpenHandler(({ url }) => { openExternal(url); return { action: 'deny' } })
  win.webContents.on('will-navigate', (event, url) => {
    if (!url.startsWith(APP_ORIGIN + '/')) { event.preventDefault(); openExternal(url) }
  })
  win.webContents.on('will-attach-webview', event => event.preventDefault())
  win.on('close', event => {
    if (!quitting) { event.preventDefault(); win.hide() }
    if (!win.isMaximized() && !win.isFullScreen()) { config.bounds = win.getBounds(); persist() }
  })
  win.once('ready-to-show', show)
  void win.loadURL(APP_ORIGIN + '/')
}

if (installerStartup || !app.requestSingleInstanceLock()) app.quit()
else {
  app.on('second-instance', show)
  app.on('before-quit', () => { quitting = true; void oauth.cancel() })
  app.on('activate', show)
  // Closing a window never quits the app; only an explicit Quit does.
  app.on('window-all-closed', () => {})
  app.whenReady().then(async () => {
    await loadConfig()
    const ses = session.defaultSession
    ses.setPermissionRequestHandler((contents, permission, callback, details) => callback(permission === 'clipboard-sanitized-write' || microphonePermission(contents, win?.webContents, permission, details, details.isMainFrame)))
    ses.setPermissionCheckHandler((contents, permission, origin, details) => permission === 'clipboard-sanitized-write' || microphonePermission(contents, win?.webContents, permission, { ...details, securityOrigin: origin }, details.isMainFrame))
    // All remote data passes through the fixed Controller gateway. Remote HTML never executes.
    // Write a new sign-in to disk at once; a crash must not sign the user out.
    ses.cookies.on('changed', () => { void ses.cookies.flushStore().catch(console.error) })
    ses.webRequest.onBeforeRequest((details, callback) => {
      const remote = details.resourceType !== 'mainFrame' && !['kami:', 'blob:', 'data:'].some(scheme => details.url.startsWith(scheme)) && details.webContentsId === windowContents
      const shell = !!details.frame && details.frame === win?.webContents.mainFrame
      callback({ cancel: remote || !mayRequest(details.url, shell) })
    })
    protocol.handle('kami', gateway({ root: path.join(__dirname, '../dist'), getController: () => controller, fetchImpl: (...args) => net.fetch(...args) }))
    setupIPC(); createWindow(); syncTray()
    updateMenus()
    powerMonitor.on('resume', () => win?.webContents.send('desktop:command', { type: 'resume' }))
  }).catch(error => { console.error(error); app.exit(1) })
}
