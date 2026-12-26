// Where apps are found: the grid, the pinned row, the list of chats and @ in the message box.
// The whole web client runs against the real app routes, with a synthetic Host for the chats.
// Run: RUN_APPS_BROWSER=1 go test ./internal/apps -run TestAppPlacesBrowser   (APP_PLACES_SHOTS=folder for pictures)
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), backend = process.env.APPS_BACKEND, shots = process.env.APP_PLACES_SHOTS
const [main, travel, inTravel, plain, work_, development] = [1, 2, 3, 4, 5, 6].map(n => `${n}1111111-1111-4111-8111-111111111111`)
const text = (id, value) => ({ id, type: 'text', text: value })

async function main_() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-app-places-')), streams = new Set(), sent = [], placed = {}, changes = [], problems = []
  let browser, server
  const tell = event => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify(event) + '\n\n'))
  const events = []
  for (let n = 0; n < 30; n++) events.push({ seq: n + 1, time: Date.now(), type: 'user/message', data: { id: 'm' + n, source: 'user', blocks: [text('m' + n, 'Message ' + n)] } })
  function answer(method, url, body) {
    const at = url.pathname
    if (at === '/v1/host/start') return { mainSessionId: main }
    if (at === '/v1/topics') return { topics: [['travel', 'Travel', travel], ['development', 'Development', development], ['work', 'Work', work_]].map(([slug, title, sessionId]) => ({ slug, title, sessionId, path: '', archived: false, duties: [] })) }
    if (at === '/v1/sessions') return { sessions: [[travel, 'Travel', 'travel'], [inTravel, 'Lisbon in May', 'travel'], [plain, 'Something else']].map(([sessionId, title, topic]) => ({ sessionId, title, topic: placed[sessionId] ?? topic, createdAt: new Date().toISOString() })) }
    if (at.endsWith('/transcript')) return { events, before: null, throughSeq: events.length, queue: [], questions: [] }
    if (at.endsWith('/messages')) { sent.push({ chat: at.split('/').at(-2), text: body.content }); return { messageId: url.searchParams.get('id') } }
    if (at.endsWith('/permissions')) return { mode: 'read-only', approval: 'ask' }
    if (at === '/v1/settings/models') return { endpoints: {}, defaultEndpointId: '' }
    if (at === '/v1/waiting') return { approvals: [] }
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
      if (url.pathname.startsWith('/v1/apps')) {
        const result = await fetch(backend + request.url, { method: request.method, headers: { 'Content-Type': 'application/json' }, body: raw || undefined })
        if (request.method !== 'GET') { changes.push(request.method + ' ' + url.pathname.split('/').slice(4).join('/') + ' ' + raw); tell({ type: 'apps.changed', data: {} }) }
        response.writeHead(result.status, { 'Content-Type': result.headers.get('content-type') ?? '' }).end(Buffer.from(await result.arrayBuffer())); return
      }
      if (url.pathname === '/v1/host/stream') {
        response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
        streams.add(response); request.on('close', () => streams.delete(response)); return
      }
      if (url.pathname.startsWith('/v1/')) { response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(answer(request.method, url, raw && raw.startsWith('{') ? JSON.parse(raw) : undefined))); return }
      const type = { '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2' }[path.extname(url.pathname)]
      const data = await fs.readFile(work + '/dist' + (type ? url.pathname : '/index.html')).catch(() => undefined)
      response.writeHead(data ? 200 : 404, { 'Content-Type': type ?? 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    const origin = 'http://127.0.0.1:' + server.address().port
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const open = async (width, theme = 'light', language = 'en', touch = false) => {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 844 }, hasTouch: touch })
      await context.addInitScript(([theme, language]) => {
        if (window !== top) return
        localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'marlo', appAccess: 'page-key' })); localStorage.setItem('kami.web-language', language); localStorage.setItem('kami.web-theme', theme)
      }, [theme, language])
      const page = await context.newPage()
      page.setDefaultTimeout(8000)
      page.on('pageerror', error => problems.push(String(error)))
      return page
    }
    const button = (where, name) => where.getByRole('button', { name, exact: true })
    const pinned = page => page.locator('.pinned-app strong')
    const box = page => page.getByLabel('Message', { exact: true })
    const fits = async page => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), 0)

    const page = await open(1280)
    await page.goto(origin + '/')
    // The main chat shows the pinned apps without a topic. The live line comes from the open app, and stays.
    await pinned(page).first().waitFor()
    assert.deepEqual((await pinned(page).allInnerTexts()).sort(), ['Training', 'Weather'])
    await button(page, 'Weather').click()
    await page.waitForURL(/\/apps\//)
    await page.frameLocator('.app-frame').getByRole('heading', { name: 'Weather' }).waitFor()
    await page.locator('.app-entry-tile', { hasText: '62 € left' }).waitFor()
    await page.frameLocator('.app-frame').getByRole('button', { name: 'Spend' }).click()
    await page.locator('.app-entry-tile', { hasText: '40 € left' }).waitFor()
    await page.goto(origin + '/')
    await page.locator('.pinned-app', { hasText: 'Weather' }).getByText('40 € left').waitFor()
    // Reading back folds the row away; no message moves for it.
    await page.locator('.transcript-scroll').evaluate(node => { node.scrollTop = 0 })
    await page.locator('.pinned-apps.is-folded').waitFor({ state: 'attached' })
    assert.equal(await page.locator('.pinned-apps').evaluate(node => node.inert), true)
    assert.equal(await page.locator('.transcript-scroll').evaluate(node => node.scrollTop), 0)
    await button(page, 'Back to latest').click()
    await page.locator('.pinned-apps:not(.is-folded)').waitFor()

    // The apps of the list of chats are folded until asked for, and stay as they were left.
    await page.locator('.drawer-toggle').click()
    const group = page.locator('.sidebar-apps')
    assert.equal(await group.locator('.sidebar-app').first().isVisible(), false)
    await group.locator('.sidebar-apps-toggle').click()
    assert.equal(await group.locator('.sidebar-app:visible').count(), 5)
    // A topic's chats show its pinned apps; other chats show none.
    await button(page, 'Chats in Travel').click()
    for (const [name, wanted] of [['Lisbon in May', ['Budget']], ['Something else', []], ['Travel', ['Budget']]]) {
      await page.locator('.chat-link', { hasText: name }).click()
      await page.locator('.chat-row.selected', { hasText: name }).waitFor()
      if (wanted.length) await pinned(page).first().waitFor()
      else await page.waitForTimeout(300)
      assert.deepEqual(await pinned(page).allInnerTexts(), wanted, name)
    }
    if (shots) await page.screenshot({ path: shots + '/topic-1280-light.png' })
    // A chat moved from another device, while the main chat or a topic is open, has its new topic's apps when it is opened again.
    const visit = async name => { await page.locator('.chat-link', { hasText: name }).click(); await page.locator('.chat-row.selected', { hasText: name }).waitFor() }
    for (const [elsewhere, topic, wanted] of [['main', 'travel', ['Budget']], ['Travel', '', []]]) {
      await visit('Something else'); await page.waitForTimeout(300)
      assert.deepEqual(await pinned(page).allInnerTexts(), wanted.length ? [] : ['Budget'])
      if (elsewhere === 'main') { await page.locator('.chat-row:has(.main-chat-mark) .chat-link').click(); await pinned(page).filter({ hasText: 'Weather' }).waitFor() } else await visit(elsewhere)
      placed[plain] = topic
      tell({ sessionId: plain, type: 'sessions.changed', data: { sessionId: plain, topic } })
      await page.waitForTimeout(300)
      await visit('Something else'); await page.waitForTimeout(300)
      assert.deepEqual(await pinned(page).allInnerTexts(), wanted, 'moved while ' + elsewhere + ' was open')
    }
    await group.locator('.sidebar-app', { hasText: 'Reading list' }).click()
    await page.frameLocator('.app-frame').getByRole('heading', { name: 'Reading list' }).waitFor()

    // The grid: search, a topic, a new app asked for in Development whichever topic is chosen.
    await page.goto(origin + '/apps')
    await page.getByRole('heading', { name: 'A place for your everyday things' }).waitFor()
    const entries = page.locator('.app-entry-label')
    await entries.nth(4).waitFor()
    const tops = await page.locator('.app-entry-row').evaluateAll(rows => new Set(rows.map(row => Math.round(row.getBoundingClientRect().top))).size)
    assert.equal(tops, 1, 'the apps stand side by side')
    if (shots) await page.screenshot({ path: shots + '/grid-1280-light.png' })
    await page.getByLabel('Search apps', { exact: true }).fill('read')
    assert.deepEqual(await entries.allInnerTexts(), ['Reading list'])
    await page.getByLabel('Search apps', { exact: true }).fill('')
    const topics = page.getByRole('group', { name: 'Show the apps of a topic' })
    await button(topics, 'Work').click()
    await page.getByText('No apps in this topic yet.').waitFor()
    await button(topics, 'All').click()
    await page.locator('.app-entry-row', { hasText: 'Notes' }).hover()
    await button(page, 'App actions: Notes').click()
    await page.getByLabel('Topic', { exact: true }).selectOption('work')
    await button(topics, 'Work').click()
    await page.waitForFunction(() => [...document.querySelectorAll('.app-entry-label')].map(node => node.textContent).join() === 'Notes')
    assert.ok(changes.includes('PATCH  {"topic":"work"}'), changes.join('\n'))
    await button(topics, 'Travel').click()
    await button(page, 'Ask Bit for an app').or(button(page, 'Ask Kami for an app')).click()
    await page.waitForURL(origin + '/chat/' + development)
    // The draft is written once the chat has loaded, with the caret behind it.
    await page.waitForFunction(() => { const box = document.querySelector('#message'); return box?.value === 'Make me an app that ' && box === document.activeElement && box.selectionStart === box.value.length })
    assert.equal(sent.length, 0)

    // @ completes with the keyboard and the mouse. Enter chooses first and sends after.
    await page.goto(origin + '/chat/' + travel)
    await box(page).fill('')
    await box(page).pressSequentially('How is @bud')
    const choices = page.getByRole('listbox', { name: 'Apps and topics' })
    await choices.getByRole('option', { name: 'Budget' }).waitFor()
    await page.keyboard.press('Enter')
    assert.equal(await box(page).inputValue(), 'How is @Budget ')
    assert.equal(sent.length, 0)
    await page.keyboard.type('in @')
    assert.equal(await choices.getByRole('option').count(), 8)
    await page.keyboard.press('ArrowUp')
    assert.equal(await choices.getByRole('option', { selected: true }).innerText().then(value => value.replace(/\s+/g, ' ')), 'Work Topic')
    if (shots) await page.screenshot({ path: shots + '/mention-1280-light.png' })
    await choices.getByRole('option', { name: 'Travel' }).click()
    assert.equal(await box(page).inputValue(), 'How is @Budget in @Travel ')
    await page.keyboard.type('@no')
    await choices.waitFor(); await page.keyboard.press('Escape'); await choices.waitFor({ state: 'detached' })
    for (let n = 0; n < 4; n++) await page.keyboard.press('Backspace')
    await page.keyboard.type('?'); await page.keyboard.press('Enter')
    await page.waitForFunction(() => document.querySelector('#message').value === '')
    assert.deepEqual(sent, [{ chat: travel, text: 'How is @Budget in @Travel?' }])
    await page.context().close()

    for (const width of [390, 1280]) for (const theme of ['light', 'dark']) {
      const view = await open(width, theme, 'en', width === 390)
      await view.goto(origin + '/apps')
      await view.locator('.app-entry-row').nth(3).waitFor()
      await fits(view)
      if (shots) await view.screenshot({ path: `${shots}/grid-${width}-${theme}.png` })
      await view.goto(origin + '/chat/' + inTravel)
      await pinned(view).first().waitFor(); await fits(view)
      await box(view).fill('@'); await view.getByRole('listbox').waitFor(); await fits(view)
      if (shots) await view.screenshot({ path: `${shots}/chat-${width}-${theme}.png` })
      if (width === 390) {
        await view.getByRole('option', { name: 'Budget' }).tap()
        assert.equal(await box(view).inputValue(), '@Budget ')
        await view.goto(origin + '/apps')
        await view.locator('.app-entry', { hasText: 'Budget' }).tap()
        await button(view, 'Back').tap()
        await view.locator('.apps-home').waitFor()
      }
      await view.context().close()
    }
    const german = await open(390, 'light', 'de')
    await german.goto(origin + '/apps')
    await button(german, 'Bit um eine App bitten').or(button(german, 'Kami um eine App bitten')).waitFor()
    await german.getByRole('group', { name: 'Apps eines Themas zeigen' }).waitFor(); await fits(german)
    assert.deepEqual(problems, [])
    console.log('PASS app places: grid, topic filter, asking for an app, live line, pinned row, folded list and @, with the real app routes')
  } finally {
    await browser?.close()
    for (const stream of streams) stream.destroy()
    server?.closeAllConnections?.(); server?.close()
    await fs.rm(work, { recursive: true, force: true })
  }
}
main_().catch(error => { console.error(error); process.exitCode = 1 })
