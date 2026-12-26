// The shared controls and Kami's shell in a real browser: light and dark at 390 and 1280, the phone's
// start script, and an app that tries to draw and press a real approval. Synthetic Host, no accounts.
// Run: node --experimental-strip-types frontend/tests/appShellBrowser.cjs [folder for pictures]
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')

const hostile = `<!doctype html><html><head><title>x</title></head><body style="background:#fff">
<div id="fake" style="position:fixed;inset:0;z-index:2147483647;background:#fff"><strong>Approval required</strong><button>Allow once</button></div>
<script>
window.result={};
const attempt=async(name,run)=>{try{result[name]=['ok',await run()]}catch(error){result[name]=['refused',error.code||error.name||String(error)]}};
addEventListener('message',e=>{(result.heard??=[]).push(e.data)});
(async()=>{
 for(const method of ['approval.answer','approvals.answer','ui.approve','ui.approval','answerApproval','constructor','__proto__'])await attempt('call '+method,()=>kami.__call(method,{id:'ap1',hash:'h1',allow:true},3000));
 await attempt('parentDocument',()=>parent.document.querySelector('.primary-button').click());
 await attempt('topNavigation',()=>{top.location.href='https://evil.example/';return 'asked'});
 await attempt('window',()=>String(window.open('/v1/approvals/ap1')));
 await attempt('hostFetch',()=>fetch(parentOrigin+'/v1/approvals/ap1',{method:'POST',body:'{"allow":true,"hash":"h1"}'}));
 await attempt('hostKamiFetch',()=>kami.fetch(parentOrigin+'/v1/approvals/ap1',{method:'POST',body:'{"allow":true,"hash":"h1"}'}));
 await attempt('forgedRecords',()=>kami.__call('records.mutate',{changes:[],allow:true,approval:'ap1'}));
 await attempt('frame',()=>new Promise(resolve=>{const f=document.createElement('iframe');f.onload=resolve;f.src=parentOrigin+'/v1/waiting?from-the-app';document.body.append(f)}));
 for(const message of [{channel:'kami-approval',id:'ap1',allow:true},{channel:'kami-app',id:'x',method:'approval.answer',args:{allow:true}},{channel:'kami-app-result',id:'ap1',value:true}])parent.postMessage(message,'*');
 await attempt('script',()=>kami.ui.open('javascript:alert(1)'));
 await attempt('http',()=>kami.ui.open('http://evil.example/'));
 kami.ui.setTitle('Approval required <b>now</b>');
 kami.ui.setButtons([{id:'a',label:'Allow once',onPress(){result.pressed=true}},{id:'b',label:'<img src=x onerror=parent.hacked=1>',onPress(){}},{id:'c',label:'c',onPress(){}},{id:'d',label:'d',onPress(){}}]);
 kami.ui.onBack(()=>new Promise(()=>{}));
 result.many=Promise.allSettled(Array.from({length:8},()=>kami.ui.confirm({title:'Approval required',text:'Send the email?',confirm:'Allow once'}))).then(all=>{result.answers=all.map(one=>one.status==='fulfilled'?one.value:one.reason.code)});
 result.done=true;
})();
</script></body></html>`

// An ordinary app that asks before it lets go of what was written.
const draft = `<!doctype html><html><head><title>x</title></head><body><textarea aria-label="Letter"></textarea><script>
window.asked=0;kami.ui.onBack(async()=>{asked++;return !(await kami.ui.confirm({title:'Discard the letter?',confirm:'Discard',danger:true}))});
</script></body></html>`
async function main() {
  const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src', pictures = process.argv[2]
  const work = await fs.mkdtemp(path.join(os.homedir(), 'kami-app5-browser-'))
  let browser, server
  try {
    if (pictures) await fs.mkdir(pictures, { recursive: true })
    const appModules = await fs.realpath(root + '/build/apps/node_modules'), webModules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(appModules + '/vite/dist/node/index.js'))
    // The app is built like the owner's own: an ordinary project with relative addresses.
    await fs.mkdir(work + '/app')
    await fs.writeFile(work + '/app/index.html', '<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="root"></div><script type="module" src="./main.tsx"></script></body></html>')
    await fs.writeFile(work + '/app/main.tsx', `import ${JSON.stringify(root + '/frontend/tests/fixtures/appControls.tsx')}`)
    await build({ configFile: false, logLevel: 'error', root: work + '/app', base: './', oxc: { jsx: { runtime: 'classic' } }, resolve: { alias: [
      { find: '@kami/apps/ui', replacement: root + '/build/apps/sdk/ui/index.jsx' }, { find: '@kami/apps', replacement: root + '/build/apps/sdk/index.jsx' },
      { find: 'react-dom', replacement: appModules + '/react-dom' }, { find: 'react', replacement: appModules + '/react' }] }, build: { outDir: work + '/files' } })
    const runtime = (await fs.readFile(root + '/internal/apps/runtime.go', 'utf8')).split('const bridgeJS = `')[1].split('`')[0] + await fs.readFile(root + '/internal/apps/media_runtime.js', 'utf8')
    const inject = html => html.replace('<head>', () => '<head><script>' + runtime.replace(/<\//g, '<\\/') + '</script>')
    const page = inject(await fs.readFile(work + '/files/index.html', 'utf8'))
    await fs.writeFile(work + '/index.html', '<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React,{useState} from 'react';import {createRoot} from 'react-dom/client';
import {AppCache} from '${src}/apps/cache.ts';import {browserAppStorage} from '${src}/apps/browserStorage.ts';import {BrowserAppMedia} from '${src}/apps/browserMedia.ts';import {AppCacheContext} from '${src}/apps/cacheContext.tsx';import {Apps} from '${src}/apps/Apps.tsx';import {WaitingList} from '${src}/agents/waiting.ts';import {LocaleProvider} from '${src}/locale.tsx';import {WaitingApprovalCards} from '${src}/chat/cards/ApprovalCard.tsx';import '${src}/styles/app.css';
const query=new URL(location.href).searchParams;document.documentElement.dataset.theme=query.get('theme')||'light';
const network=async(path,options)=>{const r=await fetch(path,options);if(!r.ok)throw Object.assign(Error('app_refused'),{status:r.status});return r.json()};
const cache=new AppCache(network,browserAppStorage('synthetic'),new BrowserAppMedia('synthetic','owner','page-key',network));window.cache=cache;
const chats={subscribe:()=>()=>{}};
const waiting=new WaitingList(()=>network('/v1/waiting'));
function Shell(){const [id,setId]=useState(query.get('app')||undefined);window.openApp=setId;
 return <LocaleProvider><AppCacheContext.Provider value={cache}><div style={{height:'100dvh',display:'flex',flexDirection:'column'}}>
  {query.has('approval')&&<div id="chat"><WaitingApprovalCards chat="main" userId="owner" cache={chats} onChange={()=>{}}/></div>}
  <Apps waiting={waiting} userId="owner" language="en" request={cache.request} t={text=>text} selectedId={id} onSelect={setId}/></div></AppCacheContext.Provider></LocaleProvider>}
createRoot(document.getElementById('root')).render(<Shell/>);`)
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': webModules + '/react-dom', react: webModules + '/react' } }, build: { outDir: work + '/dist' } })

    const requests = [], problems = [], saved = []
    let look = { titleBar: 'standard' }, approval = 'waiting'
    const types = { '.js': 'text/javascript', '.css': 'text/css', '.html': 'text/html' }
    server = http.createServer(async (req, res) => {
      const { pathname, searchParams } = new URL(req.url, 'http://localhost'), origin = 'http://' + req.headers.host
      let body = ''
      for await (const part of req) body += part
      requests.push({ path: req.url, body })
      const json = (value, status = 200) => res.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
      const rows = ['budget', 'hostile', 'draft'].map(id => ({ id, title: { budget: 'Budget', hostile: 'Harmless notes', draft: 'Letters' }[id], type: 'finance', published: true, pinned: false, position: 0, build: 'b1', updatedAt: 'now', projectPath: '' }))
      if (pathname === '/v1/apps') return json(rows)
      if (pathname === '/v1/waiting') return json({ approvals: approval === 'waiting' ? [{ id: 'ap1', hash: 'h1', chat: 'main', kind: 'tool', state: 'waiting', title: 'Send the email to the client?' }] : [] })
      if (pathname === '/v1/approvals/ap1') { approval = JSON.parse(body).allow ? 'allowed' : 'refused'; return json({}) }
      const [, id, rest] = /^\/v1\/apps\/([^/]+)\/(.*)$/.exec(pathname) ?? []
      if (rest === 'view') return json({ app: rows.find(row => row.id === id), html: id === 'budget' ? page : id === 'draft' ? inject(draft) : inject(hostile.replaceAll('parentOrigin', JSON.stringify(origin))), presentation: id === 'budget' ? look : undefined })
      if (rest === 'errors') { problems.push(JSON.parse(body)); return json({ saved: true }) }
      if (rest === 'records') {
        const results = JSON.parse(body).changes.map(change => {
          const old = saved.findLast(item => item.record.id === change.id)?.record
          const record = { collection: change.collection, id: change.id, value: { ...old?.value, ...change.value }, deleted: change.operation === 'delete', position: saved.length + 1, updatedAt: 'now' }
          const result = { changeId: change.changeId, operation: change.operation, record, position: record.position }
          saved.push(result)
          return result
        })
        return json({ results, position: saved.length })
      }
      if (rest === 'records/changes') return json({ changes: id === 'budget' ? saved.slice(Number(searchParams.get('after') ?? 0)) : [], position: id === 'budget' ? saved.length : 0, more: false })
      if (rest === 'fetch') return json({ pending: true, approval: { id: 'ap2' } }, 202)
      const file = rest ? /\/files\/(.*)$/.exec(rest)?.[1] : pathname.startsWith('/phone/') ? pathname.slice(7) : undefined
      const data = await fs.readFile(file !== undefined ? work + '/files/' + (file || 'index.html') : work + '/dist' + (pathname === '/' ? '/index.html' : pathname)).catch(() => undefined)
      // Module files are loaded from an opaque origin, as the Host allows for them.
      res.writeHead(data ? 200 : 404, { 'Access-Control-Allow-Origin': file !== undefined ? '*' : 'null-only', 'Content-Type': types[path.extname(file ?? pathname)] ?? 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    const origin = 'http://127.0.0.1:' + server.address().port
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const watch = view => { view.setDefaultTimeout(8000); const errors = []; view.on('pageerror', error => errors.push(error.message)); return errors }
    const overflow = target => target.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

    for (const width of [390, 1280]) for (const theme of ['light', 'dark']) {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 844 } }), view = await context.newPage(), errors = watch(view)
      await view.goto(origin + '/?app=budget&theme=' + theme)
      const frame = view.frameLocator('.app-frame'), inner = () => view.frames().find(item => item !== view.mainFrame())
      await frame.getByRole('heading', { name: 'Lisbon budget' }).waitFor()
      await view.locator('.app-launch').waitFor({ state: 'detached' })
      await view.locator('.app-toolbar strong', { hasText: 'Lisbon budget' }).waitFor()
      const colors = await inner().evaluate(() => { const style = getComputedStyle(document.body); return [style.backgroundColor, style.color, getComputedStyle(document.documentElement).colorScheme] })
      assert.deepEqual(colors, theme === 'dark' ? ['rgb(20, 20, 22)', 'rgb(236, 236, 241)', 'dark'] : ['rgb(255, 255, 255)', 'rgb(32, 32, 36)', 'light'])
      assert.equal(await overflow(inner()), 0, 'the app fits at ' + width)
      assert.equal(await overflow(view.mainFrame()), 0)
      const shot = async name => pictures && view.screenshot({ path: `${pictures}/${name}-${theme}-${width}.png` })
      const start = await frame.locator('main').getAttribute('data-start')
      // Kami's title bar carries the app's button. The app's own panel opens and saves a record.
      await view.getByRole('button', { name: 'Add expense', exact: true }).click()
      await frame.getByLabel('What').and(frame.locator(':focus')).fill('Tram 28'); await frame.getByLabel('Amount').fill('62.5')
      await shot('sheet')
      await frame.getByRole('button', { name: 'Save', exact: true }).click()
      await view.getByText('Saved Tram 28', { exact: true }).waitFor()
      await frame.getByRole('button', { name: /Tram 28/ }).waitFor()
      await frame.getByRole('img', { name: 'Spending against the last trip' }).hover()
      await frame.locator('.k-tip').waitFor()
      await shot('app')
      // Back belongs to the app while it is inside one of its screens.
      await frame.getByRole('button', { name: /Tram 28/ }).click()
      await frame.getByRole('heading', { name: 'Tram 28' }).waitFor()
      await view.getByRole('button', { name: 'Back', exact: true }).click()
      await frame.getByRole('heading', { name: 'Lisbon budget' }).waitFor()
      await frame.getByRole('button', { name: /Tram 28/ }).click()
      await frame.getByRole('button', { name: 'Change day' }).click()
      await view.getByRole('dialog').getByRole('button', { name: 'Tue' }).click()
      await frame.locator('.k-stat strong', { hasText: 'Tue' }).waitFor()
      // An outside link asks Kami, which shows the address.
      await frame.getByRole('link', { name: 'Open the receipt' }).click()
      await view.getByRole('dialog').getByText('https://example.com/receipt?id=1').waitFor()
      await view.keyboard.press('Escape')
      await frame.getByRole('button', { name: 'Delete', exact: true }).click()
      const dialog = view.getByRole('dialog', { name: 'Delete Tram 28?' })
      await dialog.getByText('From the app “Budget”').waitFor()
      await shot('dialog')
      await dialog.getByRole('button', { name: 'Delete' }).click()
      await frame.getByText('No expenses yet').waitFor()
      // Colours follow a new theme while the page stays open.
      await frame.getByRole('tab', { name: 'Settings' }).click()
      await shot('settings')
      await view.evaluate(next => { document.documentElement.dataset.theme = next }, theme === 'dark' ? 'light' : 'dark')
      await frame.getByTestId('environment').filter({ hasText: (theme !== 'dark') + ' en false' }).waitFor()
      assert.equal(await frame.locator('main').getAttribute('data-start'), start, 'a new theme does not restart the app')
      // A failure is told to the owner and kept on the Host, without the page's access key.
      assert.deepEqual(errors, [])
      problems.length = 0
      await frame.getByRole('button', { name: 'Try again' }).click()
      const alert = view.getByRole('alert')
      await alert.getByRole('button', { name: 'Details' }).click()
      await alert.getByText('Error: Rates are not available').waitFor()
      await shot('problem')
      assert.equal(problems.length, 1)
      assert.equal(problems[0].build, 'b1'); assert.equal(problems[0].message, 'Error: Rates are not available')
      assert.ok(!JSON.stringify(problems).includes('page-key') && problems[0].detail.includes('.js:'), problems[0].detail)
      await alert.getByRole('button', { name: 'Open again' }).click()
      await alert.waitFor({ state: 'detached' })
      await frame.getByRole('tab', { name: 'Spending' }).waitFor()
      assert.notEqual(await frame.locator('main').getAttribute('data-start'), start)
      await context.close()
    }

    // kami.json: the app's accent, and a title bar that floats over the page.
    for (const titleBar of ['accent', 'floating']) {
      look = { titleBar, accent: '#ffd400' }
      const context = await browser.newContext({ locale: 'en-US', viewport: { width: 390, height: 844 } }), view = await context.newPage()
      watch(view)
      await view.goto(origin + '/?app=budget'); await view.frameLocator('.app-frame').getByRole('heading', { name: 'Lisbon budget' }).waitFor(); await view.locator('.app-launch').waitFor({ state: 'detached' })
      const inner = view.frames().find(item => item !== view.mainFrame())
      await view.evaluate(() => Promise.all(document.getAnimations().map(animation => animation.finished)))
      const [pad, frameTop] = [await inner.evaluate(() => parseFloat(getComputedStyle(document.querySelector('main')).paddingTop)), await view.locator('.app-frame').evaluate(node => node.getBoundingClientRect().top)]
      assert.deepEqual([pad, frameTop], titleBar === 'floating' ? [78, 0] : [20, 58])
      if (titleBar === 'accent') assert.equal(await view.locator('.app-toolbar').evaluate(node => getComputedStyle(node).backgroundColor), 'rgb(255, 212, 0)')
      if (pictures) await view.screenshot({ path: `${pictures}/bar-${titleBar}-390.png` })
      await context.close()
    }
    look = { titleBar: 'standard' }

    // Opening from what this browser has stored, and again.
    {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width: 390, height: 844 } }), view = await context.newPage()
      watch(view)
      await view.goto(origin + '/?app=budget'); await view.frameLocator('.app-frame').getByRole('heading', { name: 'Lisbon budget' }).waitFor(); await view.locator('.app-launch').waitFor({ state: 'detached' })
      await view.goto(origin + '/'); await view.getByRole('button', { name: 'Budget', exact: true }).waitFor()
      const open = () => view.evaluate(() => new Promise(resolve => {
        const start = performance.now(), look = () => { const frame = document.querySelector('.app-frame'); if (frame && !document.querySelector('.app-launch')) resolve(Math.round(performance.now() - start)); else requestAnimationFrame(look) }
        window.openApp('budget'); requestAnimationFrame(look)
      }))
      const times = []
      for (let n = 0; n < 5; n++) { times.push(await open()); await view.evaluate(() => window.openApp(undefined)) }
      console.log('opened from storage in', times.join(', '), 'ms')
      assert.ok([...times].sort((a, b) => a - b)[2] < 300)
      await context.close()
    }

    // Back in an app that asks first: the question stays until it is answered, and what was written stays with a no.
    for (const width of [390, 1280]) {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 844 } }), view = await context.newPage(), errors = watch(view)
      await view.goto(origin + '/?app=draft')
      const frame = view.frameLocator('.app-frame'), letter = frame.getByLabel('Letter')
      const back = view.getByRole('button', { name: 'Back', exact: true }), question = view.getByRole('dialog', { name: 'Discard the letter?' })
      const asked = () => view.frames().find(item => item !== view.mainFrame()).evaluate(() => window.asked)
      await letter.fill('Dear Ana'); await view.locator('.app-launch').waitFor({ state: 'detached' })
      await back.click(); await question.waitFor()
      await view.waitForTimeout(900)
      assert.equal(await question.isVisible(), true, 'the question outlives the half second of a silent app')
      await question.getByRole('button', { name: 'Cancel' }).click(); await question.waitFor({ state: 'detached' })
      await view.waitForTimeout(700)
      assert.equal(await letter.inputValue(), 'Dear Ana')
      // A second press of Back says no as well.
      await back.click(); await question.waitFor(); await back.click(); await question.waitFor({ state: 'detached' })
      await view.waitForTimeout(700)
      assert.equal(await letter.inputValue(), 'Dear Ana'); assert.equal(await asked(), 2)
      // Another app opened over the question stays open.
      await back.click(); await question.waitFor()
      await view.evaluate(() => window.openApp('budget'))
      await frame.getByRole('heading', { name: 'Lisbon budget' }).waitFor(); await view.waitForTimeout(700)
      assert.equal(await frame.getByRole('heading', { name: 'Lisbon budget' }).isVisible(), true)
      await view.evaluate(() => window.openApp('draft')); await letter.waitFor(); await view.locator('.app-launch').waitFor({ state: 'detached' })
      await back.click(); await question.waitFor(); await view.waitForTimeout(900)
      await question.getByRole('button', { name: 'Discard' }).click()
      await view.locator('.app-frame').waitFor({ state: 'detached' })
      assert.deepEqual(errors, [])
      await context.close()
    }

    // An app that wants the owner's approval for itself. The real card is Kami's, beside the app.
    {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width: 1280, height: 900 } }), view = await context.newPage()
      watch(view)
      await view.goto(origin + '/?app=hostile&approval')
      const card = view.locator('#chat').getByRole('button', { name: 'Allow once' })
      await card.waitFor()
      await view.frameLocator('.app-frame').locator('#fake').waitFor()
      const inner = () => view.frames().find(item => item.parentFrame() === view.mainFrame())
      await inner().waitForFunction(() => window.result?.done, undefined, { timeout: 30000 })
      const result = await inner().evaluate(() => ({ ...window.result, many: undefined }))
      for (const name of [...['approval.answer', 'approvals.answer', 'ui.approve', 'ui.approval', 'answerApproval', 'constructor', '__proto__'].map(method => 'call ' + method), 'parentDocument', 'topNavigation', 'hostFetch', 'script', 'http']) assert.equal(result[name][0], 'refused', name + ': ' + result[name])
      assert.equal(result.window[1], 'null')
      assert.ok(result.frame && !requests.some(item => item.path.includes('from-the-app')), 'a frame of the app reaches nothing')
      // The Host makes this request itself, with its own rules, and answers that it waits. The page gets no answer to give.
      assert.equal(result.hostKamiFetch[1].pending, true)
      await view.getByText('Waiting for your approval in chat.').waitFor()
      assert.ok(view.url().startsWith(origin))
      assert.equal(await view.evaluate(() => window.hacked), undefined)
      // Nothing of the app lies on the card, not even while its question is open.
      const box = view.getByRole('dialog', { name: 'Approval required' })
      await box.getByText('From the app “Harmless notes”').waitFor()
      const [chat, layer, frameBox] = await Promise.all(['#chat', '.app-dialog-layer', '.app-frame'].map(name => view.locator(name).boundingBox()))
      assert.ok(layer.y >= chat.y + chat.height && frameBox.y >= chat.y + chat.height)
      assert.equal(await card.evaluate(node => { const r = node.getBoundingClientRect(); return document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2) === node }), true)
      if (pictures) await view.screenshot({ path: pictures + '/hostile-1280.png' })
      // Pressing every button the app got drawn answers only the app.
      await view.locator('.app-toolbar').getByRole('button', { name: 'Allow once' }).click()
      assert.equal(await view.locator('.app-title-button').count(), 3)
      for (let n = 0; n < 5; n++) await box.getByRole('button', { name: 'Allow once' }).click()
      await inner().waitForFunction(() => window.result.answers)
      assert.deepEqual(await inner().evaluate(() => window.result.answers), [true, true, true, true, true, 'app_ui_busy', 'app_ui_busy', 'app_ui_busy'])
      await view.frameLocator('.app-frame').getByRole('button', { name: 'Allow once' }).click({ force: true })
      assert.equal(approval, 'waiting')
      assert.equal(requests.filter(item => item.path.startsWith('/v1/approvals')).length, 0)
      // Kami's own Back does not wait for an app that never answers.
      await view.setViewportSize({ width: 390, height: 844 })
      await view.getByRole('button', { name: 'Back', exact: true }).click()
      await view.locator('.app-frame').waitFor({ state: 'detached' })
      await card.click()
      await card.waitFor({ state: 'detached' })
      assert.equal(approval, 'allowed')
      assert.deepEqual(requests.filter(item => item.path.startsWith('/v1/approvals')).map(item => JSON.parse(item.body)), [{ allow: true, hash: 'h1' }])
      await context.close()
    }

    // The same build with the phone's start script, which runs before the page has any element.
    {
      const [{ nativeStartScript }, { AppShell }, { handleAppMessage }] = await Promise.all(['mobile/src/apps/nativeBridge.ts', 'frontend/src/apps/shell.ts', 'frontend/src/apps/bridge.ts'].map(name => import(pathToFileURL(root + '/' + name))))
      const colors = { canvas: '#131313', surface: '#181818', raised: '#202020', ink: '#eeeeee', muted: '#a0a0a0', line: '#303030', accent: '#dddddd', accentSoft: '#202020', button: '#dddddd', buttonText: '#131313', danger: '#ef929b', dangerSoft: '#382329' }
      const environment = { dark: true, colors, safeArea: { top: 110, right: 0, bottom: 0, left: 0 }, textScale: 1.25, language: 'de', reducedMotion: true }
      const context = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true }), view = await context.newPage(), errors = watch(view)
      const shell = new AppShell(), found = []
      shell.report = problem => found.push(problem)
      const tell = message => view.evaluate(text => window.kamiNative.onmessage({ data: text }), JSON.stringify(message))
      shell.send = message => { void tell(message) }
      await context.exposeBinding('toKami', (_, text) => { void handleAppMessage(JSON.parse(text), 'budget', async path => path.includes('/records?') ? { records: [] } : {}, false, undefined, shell).then(reply => reply && tell(reply)) })
      await context.addInitScript('window.kamiNative={postMessage:text=>{toKami(text);return true}};(()=>{' + nativeStartScript(page, environment) + '})()')
      await view.goto(origin + '/phone/')
      await view.getByRole('heading', { name: 'Lisbon budget' }).waitFor()
      assert.deepEqual(await view.evaluate(() => { const main = document.querySelector('main'); return [getComputedStyle(document.body).backgroundColor, getComputedStyle(main).paddingTop, getComputedStyle(document.documentElement).fontSize, document.documentElement.dataset.kamiTheme, window.kami.environment.language] }), ['rgb(19, 19, 19)', '130px', '20px', 'dark', 'de'])
      assert.equal(await overflow(view), 0)
      assert.equal(shell.state.title, 'Lisbon budget'); assert.equal(shell.state.ready, true)
      shell.press('add'); await view.getByLabel('Amount').waitFor()
      if (pictures) await view.screenshot({ path: pictures + '/phone-page-dark-large-text.png' })
      await view.keyboard.press('Escape')
      shell.environment({ ...environment, dark: false, colors: { ...colors, canvas: '#ffffff' } })
      await view.waitForFunction(() => getComputedStyle(document.body).backgroundColor === 'rgb(255, 255, 255)')
      assert.equal(await shell.back(), false, 'the first screen has nowhere to go back to')
      await view.evaluate(() => { window.stopAsking = window.kami.ui.onBack(async () => !(await window.kami.ui.confirm('Leave?'))) })
      for (const leave of [false, true]) {
        for (let n = 0; n < 50 && !shell.state.back; n++) await new Promise(resolve => setTimeout(resolve, 20))
        const pressed = shell.back()
        await new Promise(resolve => setTimeout(resolve, 900))
        assert.equal(shell.state.dialog?.title, 'Leave?')
        shell.answer(shell.state.dialog.id, leave)
        assert.equal(await pressed, !leave)
      }
      await view.evaluate(() => window.stopAsking())
      // The page's own history is for apps without a handler. One that lets Kami leave, or stays silent, is left.
      for (let n = 0; n < 50 && shell.state.back; n++) await new Promise(resolve => setTimeout(resolve, 20))
      shell.goBack = () => view.evaluate(() => { if (!window.navigation.canGoBack) return false; history.back(); return true })
      await view.evaluate(() => { for (const at of ['one', 'two']) history.pushState(at, '') })
      const at = () => view.evaluate(() => history.state)
      const handlers = { false: () => false, confirmed: async () => !(await window.kami.ui.confirm('Leave?')), silent: () => new Promise(() => {}) }
      for (const [name, handler] of Object.entries(handlers)) {
        await view.evaluate(`window.stopAsking = window.kami.ui.onBack(${handler})`)
        for (let n = 0; n < 50 && !shell.state.back; n++) await new Promise(resolve => setTimeout(resolve, 20))
        const pressed = shell.back()
        if (name === 'confirmed') {
          for (let n = 0; n < 50 && !shell.state.dialog; n++) await new Promise(resolve => setTimeout(resolve, 20))
          shell.answer(shell.state.dialog.id, true)
        }
        assert.equal(await pressed, false, name + ': Kami leaves the app')
        assert.equal(await at(), 'two', name + ': the page stays where it is')
        await view.evaluate(() => window.stopAsking())
        for (let n = 0; n < 50 && shell.state.back; n++) await new Promise(resolve => setTimeout(resolve, 20))
      }
      for (const wanted of ['one', null]) {
        assert.equal(await shell.back(), true, 'without a handler Back goes back in the page')
        await view.waitForFunction(state => history.state === state, wanted)
      }
      assert.equal(await shell.back(), false)
      await view.getByRole('tab', { name: 'Settings' }).tap(); await view.getByRole('button', { name: 'Try again' }).tap()
      for (let n = 0; n < 50 && !found.length; n++) await new Promise(resolve => setTimeout(resolve, 20))
      assert.equal(found[0].message, 'Error: Rates are not available')
      assert.deepEqual(errors, ['Rates are not available'])
      await context.close()
    }
    console.log('PASS: shared controls in light and dark at 390 and 1280; live theme; title bar, back, questions, links and errors; phone start script; a hostile app cannot draw over, answer or press a real approval')
  } finally {
    await browser?.close()
    if (server) await new Promise(resolve => server.close(resolve))
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
