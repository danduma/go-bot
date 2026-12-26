// An answer that Kami corrected later says so, and leads to the correction.
// The whole web client runs against a synthetic Host that keeps the chat in pages, as the real one does.
// Run: node frontend/tests/updatedJourney.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), shots = process.argv[2]
const chat = '11111111-1111-4111-8111-111111111111'

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-updated-journey-'))
  const events = [], marks = {}, pages = [], streams = new Set(), problems = []
  let seq = 0, browser, server
  const tell = (type, data) => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ sessionId: chat, type, data }) + '\n\n'))
  const add = (type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; events.push(event); tell('session', event) }
  /** Gives the place of the answer, as the Host names it in a mark. */
  const say = (id, words) => {
    const turn = seq + 1
    add('user/message', { id: 'ask-' + id, source: 'user', blocks: [{ id: id + '-ask', type: 'text', text: 'About ' + id }] })
    add('turn/start', { turn }); add('assistant/message', { turn, step: 1, message: { id, blocks: [{ id: id + '-text', type: 'text', text: words }] } })
    const at = { messageId: id, seq }
    add('turn/end', { turn, reason: { kind: 'completed' } })
    return at
  }
  const filler = (name, count) => { for (let n = 0; n < count; n++) say(name + n, Array(12).fill('Something else.').join('\n\n')) }
  say('train', 'Your train leaves at 15:12.')
  filler('early', 6)
  marks.train = { user: '👍', updated: say('train-right', 'It leaves at 14:52, not at 15:12.') }
  filler('late', 6)
  /** The marks of a page are those on its own messages. */
  function transcript(before) {
    const all = events.filter(event => before === null || event.seq < before), page = all.slice(-20)
    const ids = new Set(page.map(event => event.data.message?.id ?? event.data.id))
    pages.push(page[0].seq)
    return { events: page, before: all.length > 20 ? page[0].seq : null, throughSeq: seq, queue: [], questions: [], drafts: [],
      marks: Object.fromEntries(Object.entries(marks).filter(([id]) => ids.has(id))) }
  }
  function answer(url) {
    const at = url.pathname
    if (at === '/v1/host/start') return { mainSessionId: chat }
    if (at === '/v1/topics') return { topics: [] }
    if (at === '/v1/sessions') return { sessions: [] }
    if (at === '/v1/apps') return []
    if (at === '/v1/waiting') return { approvals: [] }
    if (at.endsWith('/transcript')) return transcript(url.searchParams.has('before') ? Number(url.searchParams.get('before')) : null)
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
      if (url.pathname === '/v1/host/stream') {
        response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
        streams.add(response); request.on('close', () => streams.delete(response)); tell('session.cursor', { cursor: seq }); return
      }
      if (url.pathname.startsWith('/v1/')) { request.resume(); response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(answer(url))); return }
      const type = { '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2' }[path.extname(url.pathname)]
      const data = await fs.readFile(work + '/dist' + (type ? url.pathname : '/index.html')).catch(() => undefined)
      response.writeHead(data ? 200 : 404, { 'Content-Type': type ?? 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const origin = 'http://127.0.0.1:' + server.address().port
    for (const [width, language, name] of [[1280, 'en', 'Updated'], [390, 'de', 'Aktualisiert']]) {
      const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 844 }, hasTouch: width < 500 })
      await context.addInitScript(language => {
        localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'marlo', appAccess: 'page-key' })); localStorage.setItem('kami.web-language', language)
      }, language)
      const page = await context.newPage()
      page.setDefaultTimeout(8000); page.on('pageerror', error => problems.push(String(error)))
      const place = id => page.locator(`[data-place="${id}"]`)
      const shown = async id => {
        await page.locator(`[data-place="${id}"]:focus`).waitFor(); await page.waitForTimeout(300)
        assert.ok(await place(id).evaluate(item => {
          const box = item.getBoundingClientRect(), view = item.closest('.transcript-scroll').getBoundingClientRect()
          return box.top >= view.top && box.bottom <= view.bottom
        }), id + ' is in view')
      }
      await page.goto(origin + '/'); await place(events.findLast(event => event.type === 'assistant/message').data.message.id).waitFor()
      assert.equal(await place('train').count(), 0, 'the first answer is on an older page')

      // The mark comes with the page of the first answer, and leads forward to the correction.
      const earlier = page.locator('.history-actions button')
      while (!await place('train').count()) { const loaded = pages.length; await earlier.click(); for (let n = 0; n < 60 && pages.length === loaded; n++) await page.waitForTimeout(50); await page.waitForTimeout(150) }
      const updated = place('train').getByRole('button', { name, exact: true })
      await updated.waitFor()
      assert.equal(await page.locator('.message-updated').count(), 1, 'only the first answer is marked')
      await updated.scrollIntoViewIfNeeded()
      if (shots) await page.screenshot({ path: path.join(shots, `updated-${width}.png`) })
      await updated.click(); await shown('train-right')
      await updated.click(); await shown('train-right') // It leads there every time.

      // A correction that comes while the chat is open marks its answer at once.
      const old = say('fare-' + width, 'It costs 90 euros. ' + 'More. '.repeat(40)); filler('then-' + width + '-', 3)
      const right = say('fare-right-' + width, 'It costs 120 euros.')
      marks[old.messageId] = { updated: right }; tell('chat.marks', { marks: { [old.messageId]: marks[old.messageId] }, throughSeq: seq })
      await place(old.messageId).getByRole('button', { name, exact: true }).click(); await shown(right.messageId)
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), 0)
      await context.close()
      delete marks[old.messageId]
    }
    assert.deepEqual(problems, [])
    console.log('PASS updated answers: label and way to the correction, from older pages and live, at both widths')
  } catch (error) {
    if (shots) for (const context of browser?.contexts() ?? []) for (const page of context.pages()) await page.screenshot({ path: path.join(shots, 'failed.png') }).catch(() => {})
    if (problems.length) console.error(problems)
    throw error
  } finally {
    await browser?.close(); streams.forEach(stream => stream.destroy()); server?.closeAllConnections?.(); server?.close()
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
