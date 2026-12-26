// Topics in the real web app, at desktop and phone width: create Travel, talk in it, get an important message in the
// main chat, follow its link, go back, reload, and find the draft and what is unread as they were.
// The Host is the real program, built for the simulator. Its model is the script below, and it reaches nothing else.
// Run: npm run build --prefix ../frontend && node scripts/topics-smoke.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { chromium } = require('playwright')

const root = path.resolve(__dirname, '../..'), web = path.join(root, 'frontend/dist'), token = 'topics-smoke'
const NEWS = 'Flight KM-41 to Lisbon on Friday is cancelled. The next one with free seats leaves on Saturday at 9:40.'
const RULE = 'DTSTART;TZID=Europe/London:20310305T090000\nRRULE:FREQ=WEEKLY;BYDAY=MO'
const call = (name, args) => ({ type: 'function_call', name, arguments: JSON.stringify(args) })
const listen = server => new Promise(resolve => server.listen(0, '127.0.0.1', () => resolve(server.address().port)))
const read = async request => { const parts = []; for await (const part of request) parts.push(part); return Buffer.concat(parts) }

/** What Kami says. `news` is a message that its background work sends once. */
function scriptedModel() {
  const script = { news: undefined, failure: undefined }
  const texts = (body, role) => (body.input ?? []).filter(item => item.role === role).flatMap(item => typeof item.content === 'string' ? [item.content] : (item.content ?? []).map(part => part.text ?? ''))
  function answer(body) {
    const all = JSON.stringify(body), tools = (body.tools ?? []).map(tool => tool.name)
    if (all.includes('Create a concise title for an AI coding-assistant session')) return 'Hotels near the river'
    if (all.includes('Summarize the conversation ABOVE as historical evidence')) return 'They talked about a trip.'
    if (texts(body, 'system').some(text => text.startsWith('Choose memory for this message.'))) return '{"notes": [], "dates": []}'
    if (tools.includes('background_progress')) {
      const news = script.news
      script.news = undefined
      return news ? call('message_owner', news) : 'Nothing to do.'
    }
    const said = texts(body, 'user').filter(text => !text.startsWith('Current runtime context.') && !text.startsWith('Time sampled')).at(-1) ?? ''
    if (said.includes('already written to the user in the topic')) return 'Your Friday flight is cancelled.'
    if (said.includes('[SCHEDULE REMINDER')) return 'Fares to Lisbon went down to 89 euros.'
    if (said.includes('Check the fares every Monday') && body.input.at(-1).type !== 'function_call_output') {
      return call('topics', { action: 'set_duty', slug: 'travel-2', title: 'Check fares', when: 'schedule', rrule: RULE, instructions: 'Check the fares to Lisbon.' })
    }
    return 'You wrote: ' + said
  }
  const server = http.createServer(async (request, response) => {
    try {
      const body = JSON.parse(await read(request)), part = answer(body), id = String((body.input ?? []).length)
      const output = typeof part === 'string' ? { type: 'message', id: 'msg_' + id, role: 'assistant', content: [{ type: 'output_text', text: part }] } : { ...part, id: 'fc_' + id, call_id: 'call_' + id }
      const reply = { id: 'resp', status: 'completed', output: [output] }
      response.setHeader('Content-Type', body.stream ? 'text/event-stream' : 'application/json')
      response.end(body.stream ? 'event: response.completed\ndata: ' + JSON.stringify({ type: 'response.completed', response: reply }) + '\n\n' : JSON.stringify(reply))
    } catch (error) { script.failure = error; response.writeHead(400); response.end() }
  })
  return { script, server }
}

/** Starts the Host in a folder of its own. On a Mac the system also keeps it out of the home folder and off the internet. */
async function startHost(program, folder, modelPort, programs = '/usr/bin:/bin') {
  const data = path.join(folder, 'data'), state = path.join(folder, 'state'), temporary = path.join(folder, 'tmp')
  for (const each of [data, state, temporary]) await fs.mkdir(each, { recursive: true })
  await fs.writeFile(path.join(state, 'zone'), 'Europe/London')
  await fs.writeFile(path.join(state, 'model.json'), JSON.stringify({ url: 'http://127.0.0.1:' + modelPort + '/v1', key: 'scripted', name: 'scripted', protocol: 'responses', effort: '' }), { mode: 0o600 })
  const env = {
    PATH: programs, HOME: data, TMPDIR: temporary, LANG: 'en_US.UTF-8', TZ: 'Europe/London', GIN_MODE: 'release',
    HOST_ACCOUNT_ID: 'owner', HOST_ID: 'simulated', HOST_API_TOKEN: token, KAMI_SIM_DATA: data, KAMI_SIM_STATE: state, KAMI_SIM_TIME: '2031-03-05T08:00:00Z',
    KAMI_SIM_PRESENT: 'off', KAMI_SIM_REACHABLE: JSON.stringify(process.platform === 'darwin' ? ['127.0.0.1:' + modelPort] : ['everything']),
    KAMI_PLUGIN_CATALOG_URL: 'http://127.0.0.1:9/', KAMI_APP_CATALOG_URL: 'http://127.0.0.1:9/',
  }
  const own = JSON.stringify(folder), home = JSON.stringify(os.homedir())
  const profile = `(version 1)(allow default)(deny file-read-data file-write* (subpath ${home}))(deny file-write*)(allow file-read-data (literal ${JSON.stringify(program)}))
    (allow file-read* file-write* (subpath ${own}))(allow file-write* (subpath "/dev"))(deny network-outbound)(allow network-outbound (remote ip "localhost:${modelPort}"))`
  const [command, ...args] = process.platform === 'darwin' ? ['/usr/bin/sandbox-exec', '-p', profile, program] : [program]
  const child = spawn(command, args, { cwd: data, env, stdio: ['pipe', 'pipe', 'pipe'] }) // It ends when its input does.
  let log = ''
  const ended = new Promise(resolve => child.once('exit', resolve))
  const port = await new Promise((resolve, reject) => {
    const hear = chunk => { log += chunk; const ready = /Host ready: 127\.0\.0\.1:(\d+) /.exec(log); if (ready) resolve(Number(ready[1])) }
    child.stdout.on('data', hear); child.stderr.on('data', hear)
    child.once('error', reject); ended.then(code => reject(new Error('the Host ended with ' + code + '\n' + log.slice(-3000))))
  })
  async function api(method, address, body) {
    const response = await fetch('http://127.0.0.1:' + port + address, { method, headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) })
    const text = await response.text()
    assert.ok(response.ok, method + ' ' + address + ': ' + response.status + ' ' + text)
    return text ? JSON.parse(text) : undefined
  }
  return { port, api, log: () => log, idle: () => api('GET', '/internal/sim/idle?within=60s'), stop: async () => { child.kill('SIGTERM'); await ended } }
}

/** Serves the web app, and stands where the controller stands between it and the Host. */
function gateway(host, main) {
  const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2', '.json': 'application/json' }
  return http.createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost'), send = value => { request.resume(); response.setHeader('Content-Type', 'application/json'); response.end(JSON.stringify(value)) }
    if (!url.pathname.startsWith('/v1/')) {
      const file = path.join(web, path.normalize(url.pathname)), found = path.extname(file) && await fs.readFile(file).catch(() => undefined)
      response.setHeader('Content-Type', types[found ? path.extname(file) : '.html'] ?? 'application/octet-stream')
      return response.end(found || await fs.readFile(path.join(web, 'index.html')))
    }
    if (url.pathname === '/v1/capabilities') return send({ protocols: ['responses'] })
    if (url.pathname === '/v1/session') return send({ userId: 'owner', appAccess: 'x' })
    if (url.pathname === '/v1/host') return send({ status: 'running' })
    if (url.pathname === '/v1/host/start') return send({ mainSessionId: main })
    const onward = http.request({ host: '127.0.0.1', port: host.port, path: request.url, method: request.method, headers: { ...request.headers, host: '127.0.0.1:' + host.port, authorization: 'Bearer ' + token } }, answer => { response.writeHead(answer.statusCode, answer.headers); answer.pipe(response) })
    onward.on('error', () => response.destroy())
    response.on('close', () => onward.destroy())
    request.pipe(onward)
  })
}

async function journey(browser, program, work, width, shots) {
  const { script, server: model } = scriptedModel()
  const host = await startHost(program, await fs.realpath(await fs.mkdtemp(path.join(work, 'host-'))), await listen(model))
  const { mainSessionId: main } = await host.api('POST', '/internal/host/sessions/main', { locale: 'en' })
  await host.idle()
  const server = gateway(host, main), origin = 'http://127.0.0.1:' + await listen(server)
  const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 900 }, hasTouch: width < 760, reducedMotion: 'reduce' }), page = await context.newPage(), problems = []
  page.setDefaultTimeout(8_000)
  page.on('pageerror', error => problems.push(String(error)))
  // This Host runs without the image, where the coding agents and plugins are.
  const absent = /\/v1\/(agents(\/tasks)?|host\/plugins\/prepare)$/
  page.on('console', message => { if (message.type() === 'error' && !absent.test(message.location().url)) problems.push(message.text() + ' ' + message.location().url) })
  await context.route(url => url.origin !== origin, route => { problems.push('outside request ' + route.request().url()); return route.abort() })
  await page.addInitScript(() => localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'owner', appAccess: 'x' })))

  const phone = width < 760, sidebar = page.locator('#chat-sidebar'), field = page.locator('.composer textarea'), dialog = page.locator('dialog[open]')
  const button = (name, where = page) => where.getByRole('button', { name, exact: typeof name === 'string' })
  const settled = async (check, what) => { for (let left = 160; !await check(); left--) { assert.ok(left, 'not settled: ' + what); await page.waitForTimeout(50) } }
  const shot = async name => { if (shots) { await page.waitForTimeout(300); await page.screenshot({ path: path.join(shots, 'topics-' + width + '-' + name + '.png') }) } }
  const fits = async what => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth || [...document.querySelectorAll('.transcript-scroll, .session-list, .header-menu-panel, dialog[open]')].some(item => item.scrollWidth > item.clientWidth + 1)), false, what + ' is wider than the screen')
  const chats = async () => {
    if (await sidebar.evaluate(item => item.inert)) await (phone ? page.locator('[aria-controls="chat-sidebar"]:visible').first() : page.locator('.rail-links > button').first()).click()
    await settled(() => sidebar.evaluate(item => !item.inert), 'the list of chats is open')
  }
  const row = title => sidebar.locator('.chat-row').filter({ has: page.locator('.chat-link[title="' + title + '"]') })
  const unread = async title => { const mark = row(title).locator('.unread-mark > [aria-hidden]'); return await mark.count() ? Number(await mark.innerText()) : 0 }
  const go = async title => { await chats(); await row(title).locator('.chat-link').click(); await field.waitFor() }
  const act = async (title, action) => { await chats(); await button('Actions for ' + title, row(title)).click(); await page.getByRole('menuitem', { name: action, exact: true }).click() }
  const name = async value => { await dialog.locator('input').fill(value); await button('Save', dialog).click(); await dialog.waitFor({ state: 'detached' }) }
  const say = async text => { await field.fill(text); await button('Send message').click(); await page.getByText('You wrote: ' + text).waitFor() }
  const inView = async (item, what) => { await item.waitFor(); await settled(() => item.evaluate(node => { const box = node.getBoundingClientRect(); return box.top >= 0 && box.bottom <= innerHeight }), what) }
  const slugAt = () => new URL(page.url()).pathname
  const topic = async title => (await host.api('GET', '/v1/topics?archived=true')).topics.find(item => item.title === title)
  try {
    // A new account has a few topics. The one in the way gets another name and is put away.
    await page.goto(origin); await button('Skip').click(); await chats()
    await row('Work').waitFor()
    assert.deepEqual(await sidebar.locator('h3').allInnerTexts(), ['Topics', 'Side chats'])
    assert.equal(await sidebar.locator('.chat-row').first().locator('.main-chat-mark').count(), 1, 'the main chat is first')
    await act('Travel', 'Rename topic'); await name('Old trips'); await row('Old trips').waitFor()
    await act('Old trips', 'Archive topic'); await row('Old trips').waitFor({ state: 'detached' })

    // A new topic needs only a name, and opens its own chat.
    await button('New topic', sidebar).click()
    assert.equal(await dialog.locator('input, select, textarea').count(), 1)
    await fits('the dialog'); await shot('new-topic'); await name('Travel'); await field.waitFor()
    const travel = await topic('Travel')
    assert.equal(travel.slug, 'travel-2')
    await settled(() => slugAt() === '/chat/' + travel.sessionId, 'the chat of the new topic is open')
    await say('I fly to Lisbon on Friday')
    await say('Check the fares every Monday').catch(async error => { if (!await page.getByText('Check the fares every Monday').count()) throw error })
    await settled(async () => (await topic('Travel')).duties.length === 1, 'the duty is made')
    await host.idle()

    // One more chat inside it, which stays in the topic.
    await chats(); await button('New chat in Travel', sidebar).click(); await settled(() => slugAt() !== '/chat/' + travel.sessionId, 'another chat is open')
    await say('Which hotel is near the river?')
    const hotels = slugAt().split('/').at(-1), inside = sidebar.getByRole('group', { name: 'Chats in Travel' })
    await chats(); await inside.locator('.chat-link[title="Hotels near the river"]').waitFor(); await fits('the list of chats'); await shot('sidebar')
    const rows = (await host.api('GET', '/v1/sessions')).sessions
    assert.equal(rows.find(item => item.sessionId === hotels).topic, 'travel-2')

    // A draft with a topic as a chip, chosen from the list that @ opens.
    await go('Travel')
    await field.fill('Ask for a window seat, and tell '); await field.press('End'); await field.pressSequentially('@Wor')
    await page.getByRole('option', { name: /Work/ }).click()
    await page.locator('.draft-tags').getByText('Work').waitFor(); await fits('the draft'); await shot('draft')
    const draft = await field.inputValue()
    assert.match(draft, /@Work/)

    // In the main chat an important message comes in. Its own text is in the topic.
    await go('Kami'); await page.waitForTimeout(500)
    script.news = { topic: 'travel-2', text: NEWS, important: true, chance: 0.9, reason: 'They fly on Friday' }
    await host.api('PUT', '/v1/settings/proactive', { enabled: true })
    await page.getByText('Your Friday flight is cancelled.').waitFor(); await host.idle()
    await chats(); await settled(async () => await unread('Travel') > 0, 'the topic has something new')
    assert.equal(await unread('Kami'), 0, 'the chat on the screen has nothing new')
    if (!phone) await page.locator('.rail-links').getByLabel('New messages').waitFor()
    await shot('unread')
    const before = await unread('Travel')
    await page.reload(); await page.getByText('Your Friday flight is cancelled.').waitFor(); await chats()
    await settled(async () => await unread('Travel') === before, 'the same is unread after a reload')

    // The link leads to that message, and the draft is where it was.
    if (phone) await button('Close chats', sidebar).click()
    await page.locator('.transcript-scroll').getByRole('button', { name: /Travel/ }).last().click()
    const news = page.getByText(NEWS)
    await news.waitFor(); assert.equal(slugAt(), '/chat/' + travel.sessionId)
    await inView(news, 'the message is in view')
    assert.equal(await field.inputValue(), draft); await shot('linked')
    await settled(async () => (await topic('Travel')).unread === 0, 'the Host knows that it was read')
    await page.goBack(); await page.getByText('Your Friday flight is cancelled.').waitFor()
    assert.equal(slugAt().includes(travel.sessionId), false)
    await chats(); await settled(async () => await unread('Travel') === 0, 'the topic was read')

    // The duty runs while the owner is elsewhere. After a reload it is still unread, and the draft is still there.
    await host.api('POST', '/internal/sim/clock', { to: '2031-03-10T09:01:00Z', within: '60s' })
    await settled(async () => await unread('Travel') > 0, 'the result of the duty is unread')
    const waiting = await unread('Travel')
    await page.reload(); await field.waitFor(); await chats()
    await settled(async () => await unread('Travel') === waiting, 'the result is still unread')
    await go('Travel'); await page.getByText('Fares to Lisbon went down to 89 euros.').waitFor()
    assert.equal(await field.inputValue(), draft); await page.locator('.draft-tags').getByText('Work').waitFor()
    await settled(async () => (await topic('Travel')).unread === 0, 'the result was read')
    // Sent, the topic is still a chip in the message.
    await button('Send message').click(); await page.locator('.user-message .mention-chip', { hasText: 'Work' }).waitFor()
    await page.getByText('You wrote: Ask for a window seat').waitFor(); await shot('sent')

    // The link still leads to its message when that is on an older page by now.
    for (let n = 1; n <= 25; n++) { await host.api('POST', '/v1/sessions/' + travel.sessionId + '/messages', { content: 'Note ' + n }); await host.idle() }
    await go('Kami'); await page.reload(); await page.getByText('Your Friday flight is cancelled.').waitFor()
    if (!await sidebar.evaluate(item => item.inert) && phone) await button('Close chats', sidebar).click()
    await page.locator('.transcript-scroll').getByRole('button', { name: /Travel/ }).last().click()
    await inView(news, 'the older message is in view')

    // The header opens what belongs to the topic.
    const panel = page.locator('.topic-panel'), open = async () => { await button('Topic: Travel').click(); await panel.waitFor() }
    await open(); await panel.getByText(/Last result .*Fares to Lisbon went down/).waitFor(); await fits('the panel'); await shot('panel')
    const running = panel.getByRole('switch', { name: 'Run this duty: Check fares' })
    await running.evaluate(item => item.click()); await settled(async () => (await topic('Travel')).duties[0].paused, 'the duty is paused')
    await settled(async () => !await running.isChecked() && await running.isEnabled(), 'the switch shows it')
    await running.evaluate(item => item.click()); await settled(async () => !(await topic('Travel')).duties[0].paused, 'the duty runs again')
    await button(/^Goals/, panel).click(); await page.getByText('No goals in this topic yet.').waitFor()
    assert.equal(new URL(page.url()).search, '?topic=travel-2')
    await host.api('POST', '/v1/board/goals', { title: 'See Lisbon', category: 'fun', topic: 'travel-2' }); await host.api('POST', '/v1/board/goals', { title: 'Tidy the desk', category: 'fun', topic: 'work' })
    await page.reload(); await page.getByText('See Lisbon').waitFor(); assert.equal(await page.getByText('Tidy the desk').count(), 0)
    await fits('the goals'); await shot('goals')
    const filter = page.getByRole('group', { name: 'Filter by topic' })
    await button('All', filter).click(); await page.getByText('Tidy the desk').waitFor(); assert.equal(new URL(page.url()).search, '')
    await button('Work', filter).click(); await page.getByText('See Lisbon').waitFor({ state: 'detached' })
    await go('Travel'); await open(); await button(/^Tasks/, panel).click(); await page.locator('.tasks-page').getByText('Check fares').first().waitFor()
    await fits('the tasks'); await shot('tasks')
    await button('Work', filter).click(); await page.getByText('Nothing is planned in this topic.').waitFor()

    // A side chat goes into a topic, comes out again, and becomes a topic itself.
    await chats(); await button('New chat', sidebar).first().click(); await settled(() => slugAt().startsWith('/chat/') && !slugAt().includes(travel.sessionId), 'a side chat is open')
    await say('Which bike should I buy?'); const bike = slugAt().split('/').at(-1)
    await settled(async () => (await host.api('GET', '/v1/sessions')).sessions.find(item => item.sessionId === bike).unread === 0, 'a reply on the screen is read')
    await chats(); const side = sidebar.locator('section[aria-labelledby="side-heading"]')
    await side.locator('.chat-link[title="Hotels near the river"]').waitFor()
    const chatMenu = async (where, action) => { await button('Actions for Hotels near the river', where).click(); await page.getByRole('menuitem', { name: action, exact: true }).click() }
    await chatMenu(side, 'Move to a topic'); await button('Travel', dialog).click(); await dialog.waitFor({ state: 'detached' })
    await settled(async () => await inside.locator('.chat-link').count() === 2 && await side.locator('.chat-link').count() === 0, 'both chats are in the topic')
    await chatMenu(inside.locator('.chat-row').first(), 'Move out of the topic'); await side.locator('.chat-link').waitFor()
    await chatMenu(side, 'Make this a topic'); await name('Cycling'); await row('Cycling').waitFor()
    assert.equal(await side.locator('.chat-link').count(), 0); assert.ok((await topic('Cycling')).sessionId)

    // Archiving the open topic leads to the main chat. It comes back with its chats.
    await go('Travel'); await act('Travel', 'Archive topic'); await settled(() => !slugAt().includes(travel.sessionId), 'the main chat makes up for it')
    await chats(); await sidebar.getByText(/^Archived topics/).click(); await shot('archived'); await button('Bring back Travel', sidebar).click(); await row('Travel').waitFor()
    await settled(async () => await inside.locator('.chat-link').count() === 1, 'its chat is back too')
    // The keyboard opens the menu, and Escape gives the focus back.
    const link = row('Travel').locator('.chat-link')
    await link.focus(); await link.press('Shift+F10'); await page.getByRole('menuitem', { name: 'Rename topic' }).waitFor(); await page.keyboard.press('Escape')
    assert.ok(await link.evaluate(item => item === document.activeElement), 'the focus is back')
    assert.deepEqual(problems, []); assert.equal(script.failure, undefined)
  } catch (error) {
    if (shots) await page.screenshot({ path: path.join(shots, 'topics-' + width + '-failed.png') })
    console.error(width, page.url(), problems, script.failure, host.log().slice(-2500))
    throw new Error(width + ' px: ' + error.message, { cause: error })
  } finally { await context.close(); server.closeAllConnections(); server.close(); await host.stop(); model.closeAllConnections(); model.close() }
}

module.exports = { gateway, listen, read, startHost }
if (require.main === module) (async () => {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-topics-')), shots = process.argv[2]
  let browser
  try {
    const program = path.join(await fs.realpath(work), 'host')
    execFileSync('go', ['build', '-buildvcs=false', '-tags', 'sim', '-o', program, './cmd/host'], { cwd: root, stdio: 'inherit' })
    if (shots) await fs.mkdir(shots, { recursive: true })
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    // Both at once, each with a Host of its own. One that fails lets the other finish and clean up.
    const runs = await Promise.allSettled([1280, 390].map(async width => { await journey(browser, program, work, width, shots); console.log('PASS topics at ' + width) }))
    for (const run of runs) if (run.status === 'rejected') throw run.reason
  } finally { await browser?.close(); await fs.rm(work, { recursive: true, force: true }) }
})().catch(error => { console.error(error); process.exitCode = 1 })
