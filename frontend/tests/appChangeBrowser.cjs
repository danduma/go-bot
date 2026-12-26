// Changing an app by asking for it: the app's own chat, the new build, undo, older records and deletion.
// The whole web client runs against the real app and approval routes, at both widths, with a synthetic Host for the chats.
// Run: RUN_APPS_BROWSER=1 go test ./internal/apps -run TestAppChangeBrowser   (APP_CHANGE_SHOTS=folder for pictures)
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), backend = process.env.APPS_BACKEND, shots = process.env.APP_CHANGE_SHOTS
const main = '11111111-1111-4111-8111-111111111111'

async function call(method, at, body) {
  const result = await fetch(backend + at, { method, headers: { 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) })
  assert.ok(result.ok, method + ' ' + at + ' ' + result.status)
  return result.json()
}
const page_ = (title, broken) => `<html><head></head><body><h1>${title}</h1>${broken ? '<button onclick="missing()">Break</button>' : ''}</body></html>`
const publish = (app, title, broken) => call('POST', '/publish/' + app.id, { html: page_(title, broken), source: title })
const source = async app => (await call('GET', '/source/' + app.id)).source
const write = (app, value) => call('POST', `/v1/apps/${app.id}/records`, { changes: [{ changeId: crypto.randomUUID(), operation: 'put', collection: 'meals', id: 'lunch', value: { name: value } }] })
const record = async app => JSON.stringify(await call('GET', `/v1/apps/${app.id}/records/meals`))

async function run() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-app-change-')), streams = new Set(), chats = {}, sent = [], problems = []
  let browser, server, poll, seq = 0
  const chat = id => chats[id] ??= { events: [], marks: {} }
  const tell = event => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify(event) + '\n\n'))
  const add = (id, type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; chat(id).events.push(event); tell({ sessionId: id, type: 'session', data: event }) }
  const say = (id, name, words) => {
    const turn = ++seq
    add(id, 'turn/start', { turn })
    add(id, 'assistant/message', { turn, step: 1, message: { id: name, blocks: [{ id: name + '-text', type: 'text', text: words }] } })
    add(id, 'turn/end', { turn, reason: { kind: 'completed' } })
  }
  const events = async () => { for (const line of await call('GET', '/events')) tell(JSON.parse(line)) }
  let apps = []
  function answer(url, body) {
    const at = url.pathname, id = at.split('/')[3]
    if (at === '/v1/host/start') return { mainSessionId: main }
    if (at === '/v1/topics') return { topics: [] }
    if (at === '/v1/sessions') return { sessions: apps.map(app => ({ sessionId: app.chat, title: app.title, app: app.id, createdAt: new Date().toISOString() })) }
    if (at.endsWith('/transcript')) return { events: chat(id).events, marks: chat(id).marks, before: null, throughSeq: seq, queue: [], questions: [], drafts: [] }
    if (at.endsWith('/messages')) {
      sent.push({ chat: id, text: body.content })
      const message = url.searchParams.get('id')
      add(id, 'user/message', { id: message, source: 'user', blocks: [{ id: message + '-text', type: 'text', text: body.content }] })
      return { messageId: message }
    }
    if (at.endsWith('/permissions')) return { mode: 'read-only', approval: 'ask' }
    if (at === '/v1/settings/models') return { endpoints: {}, defaultEndpointId: '' }
    if (at === '/v1/board/settings') return { name: 'Bit', introduced: true }
    return {}
  }
  try {
    await fs.writeFile(work + '/index.html', '<html><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import '${root}/frontend/src/main.tsx'`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': modules + '/react-dom', react: modules + '/react' } }, build: { outDir: work + '/dist', minify: false, chunkSizeWarningLimit: 1e5 } })
    server = http.createServer(async (request, response) => {
      const url = new URL(request.url, 'http://127.0.0.1')
      let raw = ''; for await (const chunk of request) raw += chunk
      if (/^\/v1\/(apps|approvals|waiting)/.test(url.pathname)) {
        const result = await fetch(backend + request.url, { method: request.method, headers: { 'Content-Type': 'application/json' }, body: raw || undefined })
        response.writeHead(result.status, { 'Content-Type': result.headers.get('content-type') ?? '' }).end(Buffer.from(await result.arrayBuffer())); return
      }
      if (url.pathname === '/v1/host/stream') {
        response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
        streams.add(response); request.on('close', () => streams.delete(response)); return
      }
      if (url.pathname.startsWith('/v1/')) { response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(answer(url, raw.startsWith('{') ? JSON.parse(raw) : undefined))); return }
      const type = { '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2' }[path.extname(url.pathname)]
      const data = await fs.readFile(work + '/dist' + (type ? url.pathname : '/index.html')).catch(() => undefined)
      response.writeHead(data ? 200 : 404, { 'Content-Type': type ?? 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    poll = setInterval(() => void events().catch(error => problems.push(String(error))), 100)
    const origin = 'http://127.0.0.1:' + server.address().port
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const open = async (width, language = 'en', theme = 'light') => {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 844 }, hasTouch: width < 500 })
      await context.addInitScript(([theme, language]) => {
        if (window !== top) return
        localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'marlo', appAccess: 'page-key' })); localStorage.setItem('kami.web-language', language); localStorage.setItem('kami.web-theme', theme)
      }, [theme, language])
      const page = await context.newPage()
      page.setDefaultTimeout(8000)
      page.on('pageerror', error => { if (!/missing/.test(String(error))) problems.push(String(error)) })
      return page
    }
    const button = (where, name) => where.getByRole('button', { name, exact: true })
    const fits = async page => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), 0)
    /** The greeting of an empty chat would lie behind the app. */
    const noGreeting = async page => {
      await page.locator('.is-welcome').waitFor()
      assert.equal(await page.locator('.welcome-copy').isVisible(), false)
    }
    const make = async title => { const app = await call('POST', '/v1/apps', { title }); apps = await call('GET', '/v1/apps'); return apps.find(item => item.id === app.id) }

    const last = app => sent.findLast(item => item.chat === app.chat)
    const journey = async width => {
      const app = await make('Meals ' + width)
      assert.ok(app.chat, 'the row names the chat of the app')
      await publish(app, 'First')
      await write(app, 'soup')
      const page = await open(width), shot = async name => { await fits(page); if (shots) { await page.waitForTimeout(500); await page.screenshot({ path: `${shots}/${name}-${width}.png` }) } }
      const shows = title => page.frameLocator('.app-frame').getByRole('heading', { name: title, exact: true }).waitFor()
      const menu = async () => { await page.locator('.app-actions > summary').click(); return page.locator('.app-actions-menu') }
      await page.goto(origin + '/apps/' + app.id)
      await shows('First')

      // A change is asked for in the app's own chat. The open page follows it without another tap.
      await button(await menu(), 'Change this app').click()
      const bar = page.locator('.app-chat-bar')
      await bar.waitFor(); await noGreeting(page)
      assert.equal(await button(bar, 'Undo last change').count(), 0, 'a first build cannot be undone')
      await page.getByLabel('Message', { exact: true }).fill('Say Second instead')
      await button(page, 'Send message').click()
      await page.locator('.transcript').getByText('Say Second instead').waitFor()
      assert.deepEqual(last(app), { chat: app.chat, text: 'Say Second instead' })
      await publish(app, 'Second')
      say(app.chat, 'done-' + width, 'It says Second now.')
      await shows('Second')
      await button(bar, 'Undo last change').waitFor()
      await shot('panel')

      // Undo there puts back the page and its source.
      await button(bar, 'Undo last change').click()
      await bar.getByText('The last change was undone.', { exact: false }).waitFor()
      await shows('First')
      assert.equal(await source(app), 'First')

      // An answer that was corrected leads to the correction, beside the running app.
      say(app.chat, 'lunch-' + width, 'Lunch has 400 calories.'); say(app.chat, 'long-' + width, Array(60).fill('More about lunch.').join('\n\n'))
      say(app.chat, 'right-' + width, 'Lunch has 700 calories, not 400.')
      chat(app.chat).marks['lunch-' + width] = { updated: { messageId: 'right-' + width, seq } }
      tell({ sessionId: app.chat, type: 'chat.marks', data: { marks: chat(app.chat).marks, throughSeq: seq } })
      await button(page.locator(`[data-place="lunch-${width}"]`), 'Updated').click()
      await page.locator(`[data-place="right-${width}"]:focus`).waitFor()
      assert.equal(new URL(page.url()).pathname, '/apps/' + app.id); await shows('First')
      await button(page.locator('.workspace'), 'Close').click()
      await bar.waitFor({ state: 'detached' })

      // A change nobody asked for here waits for a tap, and can be undone from the menu.
      await publish(app, 'Third')
      await button(page, 'Update ready').waitFor(); await shows('First'); await shot('ready')
      await button(page, 'Update ready').click(); await shows('Third')
      await button(await menu(), 'Undo last change').click()
      await shows('First'); assert.equal(await source(app), 'First')
      await page.keyboard.press('Escape')

      // The message in the main chat leads to the message with the whole result.
      say(main, 'told-' + width, 'Meals is changed.')
      chat(main).marks['told-' + width] = { link: { topic: '', title: app.title, sessionId: app.chat, messageId: 'done-' + width, seq: 1 } }
      await page.goto(origin + '/')
      await button(page, 'Open ' + app.title).waitFor(); await shot('link')
      await button(page, 'Open ' + app.title).click()
      await page.waitForURL(origin + '/chat/' + app.chat)
      await page.locator('.transcript').getByText('It says Second now.').waitFor()
      await button(bar, 'Open app').click()
      await shows('First')

      // Older records come back only after the owner's tap on the card in the app's chat.
      await publish(app, 'Fourth')
      await write(app, 'cake')
      await button(page, 'Update ready').click(); await shows('Fourth')
      await button(await menu(), 'Versions').click()
      await page.locator('.app-versions-list li').first().waitFor(); await shot('versions')
      await page.locator('.app-versions-list li').first().getByRole('button').click()
      await page.locator('.app-versions-list').getByText('Waiting for your approval.').waitFor()
      assert.match(await record(app), /cake/)
      await button(page.locator('.app-versions-list'), 'Show request').click()
      await page.waitForURL(origin + '/chat/' + app.chat)
      await button(page.locator('[data-request]', { hasText: app.title }), 'Allow once').click()
      for (let n = 0; n < 50 && !/soup/.test(await record(app)); n++) await page.waitForTimeout(100)
      assert.match(await record(app), /soup/)

      // However many versions there are, the menu reaches its last entry.
      for (let n = 0; n < 8; n++) await publish(app, 'Build ' + n)
      await page.goto(origin + '/apps/' + app.id); await shows('Build 7')
      await button(await menu(), 'Versions').click()
      await page.locator('.app-versions-list li').nth(8).waitFor()
      await button(page.locator('.app-actions-menu'), 'Delete app').click() // It fails when something covers the entry.
      await button(page.locator('.app-delete-buttons'), 'Cancel').click()

      // An app that breaks offers to have it fixed, and to go back.
      await publish(app, 'Broken', true)
      await page.goto(origin + '/apps/' + app.id); await shows('Broken')
      await page.frameLocator('.app-frame').getByRole('button', { name: 'Break' }).click()
      const problem = page.locator('.app-problem')
      await button(problem, 'Undo last change').waitFor(); await shot('problem')
      await button(problem, 'Fix it').click()
      await bar.waitFor()
      for (let n = 0; n < 50 && last(app).text === 'Say Second instead'; n++) await page.waitForTimeout(100)
      assert.deepEqual(last(app), { chat: app.chat, text: 'Something went wrong in this app. Look at its latest errors and fix it.' })
      await button(page.locator('.workspace'), 'Close').click()

      // Delete keeps the app until the card is answered, wherever that happens.
      const ask = async () => {
        await button(await menu(), 'Delete app').click()
        await button(page.locator('.app-delete-buttons'), 'Delete app').click()
        await page.getByText('The app is deleted once you approve it.').waitFor()
        return (await call('GET', '/v1/waiting')).approvals.find(item => item.chat === main && JSON.stringify(item).includes(app.title))
      }
      const decide = (request, allow) => call('POST', '/v1/approvals/' + request.id, { allow, hash: request.hash })
      let request = await ask(); await shot('delete')
      await decide(request, false)
      await page.getByText('The app is deleted once you approve it.').waitFor({ state: 'detached' })
      await shows('Broken')
      request = await ask()
      await button(page, 'Show request').click()
      await page.waitForURL(url => !url.pathname.startsWith('/apps'))
      await button(page.locator('[data-request]', { hasText: app.title }), 'Allow once').click()
      for (let n = 0; n < 50 && (await fetch(backend + '/v1/apps/' + app.id)).status !== 404; n++) await page.waitForTimeout(100)
      assert.equal((await fetch(backend + '/v1/apps/' + app.id)).status, 404)
      await page.goto(origin + '/apps')
      await page.locator('.apps-home').waitFor(); await page.waitForTimeout(300)
      assert.equal(await page.getByText(app.title, { exact: true }).count(), 0)
      await page.context().close()
    }
    await Promise.all([1280, 390].map(journey))

    // The longest words still fit a phone, and the dark theme has the same parts.
    const app = await make('Mahlzeiten'); await publish(app, 'Eins'); await publish(app, 'Zwei')
    const german = await open(390, 'de', 'dark')
    await german.goto(origin + '/chat/' + app.chat)
    await german.locator('.app-chat-bar button').nth(1).waitFor(); await fits(german); await noGreeting(german)
    assert.doesNotMatch(await german.locator('.app-chat-bar').innerText(), /Undo|Open app/)
    if (shots) await german.screenshot({ path: shots + '/german-390.png' })
    assert.deepEqual(problems, [])
    console.log('PASS app changes: asking in the app chat, update, undo, link, older records, problem and deletion, with the real routes')
  } catch (error) {
    if (shots) for (const context of browser?.contexts() ?? []) for (const page of context.pages()) await page.screenshot({ path: shots + '/failed.png' }).catch(() => {})
    if (problems.length) console.error(problems)
    throw error
  } finally {
    clearInterval(poll)
    await browser?.close()
    for (const stream of streams) stream.destroy()
    server?.closeAllConnections?.(); server?.close()
    await fs.rm(work, { recursive: true, force: true })
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
