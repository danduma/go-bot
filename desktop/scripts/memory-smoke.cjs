// The Memory page in the real web app, at desktop and phone width: search and read notes, edit one while a second window
// changes it, see both versions, delete one and reload, ask why Kami answered so, and tell it that a note is not relevant.
// The Host is the real program, built for the simulator. Its model is the script below, and it reaches nothing else.
// Run: npm run build --prefix ../frontend && node scripts/memory-smoke.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { chromium } = require('playwright')
const { gateway, listen, read, startHost } = require('./topics-smoke.cjs')

const root = path.resolve(__dirname, '../..'), ripgrep = path.dirname(execFileSync('/usr/bin/which', ['rg'], { encoding: 'utf8' }).trim())
const call = args => ({ type: 'function_call', name: 'memory', arguments: JSON.stringify(args) })

/** Kami looks Bo up before it answers, and saves a rule when a note was not relevant. */
function scriptedModel() {
  const script = { failure: undefined, dropped: '' }
  function answer(body) {
    const all = JSON.stringify(body), input = body.input ?? []
    if (all.includes('Create a concise title for an AI coding-assistant session')) return 'Bo'
    const texts = input.filter(item => item.role === 'user').flatMap(item => typeof item.content === 'string' ? [item.content] : (item.content ?? []).map(part => part.text ?? ''))
    const said = texts.filter(text => !text.startsWith('Current runtime context.') && !text.startsWith('Time sampled')).at(-1) ?? '', answered = input.at(-1).type === 'function_call_output'
    if (said.includes('is not relevant here')) {
      script.dropped = said
      return answered ? 'Understood, I leave Bo out of this.' : call({ action: 'save', place: 'me', type: 'Preference', title: 'Bo and trips', body: 'Leave Bo out when a trip is planned.' })
    }
    if (said.includes('Where does Bo live?')) return answered ? 'Bo lives in Porto.' : call({ action: 'read', path: 'people/bo.md' })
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

async function journey(browser, program, work, width, shots) {
  const { script, server: model } = scriptedModel()
  const host = await startHost(program, await fs.realpath(await fs.mkdtemp(path.join(work, 'host-'))), await listen(model), ripgrep + ':/usr/bin:/bin')
  const { mainSessionId: main } = await host.api('POST', '/internal/host/sessions/main', { locale: 'en' })
  await host.idle()
  const at = note => '/v1/memory/notes?path=' + encodeURIComponent(note)
  for (const [note, title, text] of [
    ['people/anna.md', 'Anna', 'Likes **night trains**.\n\n- Birthday: 4 May\n- Allergic to nuts'], ['people/bo.md', 'Bo', 'Lives in Porto.'],
    ['topics/travel/lisbon.md', 'Lisbon trip', 'Flight KM-41 on Friday. The hotel is near the river.']]) await host.api('PUT', at(note), { title, text })
  const server = gateway(host, main), origin = 'http://127.0.0.1:' + await listen(server), phone = width < 760, problems = []
  const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 900 }, hasTouch: phone, reducedMotion: 'reduce' })
  await context.addInitScript(() => localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'owner', appAccess: 'x' })))
  await context.route(url => url.origin !== origin, route => { problems.push('outside request ' + route.request().url()); return route.abort() })
  // This Host runs without the image, where the coding agents and plugins are. A refused save is part of the journey.
  const expected = /\/v1\/(agents(\/tasks)?|host\/plugins\/prepare|memory\/notes\?.*)$/
  const window = async () => {
    const page = await context.newPage()
    page.setDefaultTimeout(8_000)
    // Without the image there are no plugins to prepare. The owner would close that message too.
    await page.addLocatorHandler(page.locator('.preparation-banner').getByRole('button', { name: 'Dismiss' }), item => item.evaluate(node => node.click()))
    page.on('pageerror', error => problems.push(String(error)))
    page.on('console', message => { if (message.type() === 'error' && !expected.test(message.location().url)) problems.push(message.text() + ' ' + message.location().url) })
    return page
  }
  const page = await window()
  const button = (name, where = page) => where.getByRole('button', { name, exact: typeof name === 'string' })
  const settled = async (check, what) => { for (let left = 160; !await check(); left--) { assert.ok(left, 'not settled: ' + what); await page.waitForTimeout(50) } }
  const shot = async (name, from = page) => { if (shots) { await from.waitForTimeout(200); await from.screenshot({ path: path.join(shots, 'memory-' + width + '-' + name + '.png') }) } }
  const fits = async what => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth || [...document.querySelectorAll('.memory-list, .memory-note, dialog[open]')].some(item => item.scrollWidth > item.clientWidth + 1)), false, what + ' is wider than the screen')
  const list = page.locator('.memory-list'), pane = page.locator('.memory-note'), row = title => list.locator('.memory-row').filter({ has: page.locator('strong', { hasText: new RegExp('^' + title + '$') }) })
  const editor = where => where.locator('.memory-fields textarea')
  const menu = async name => { if (phone) { await page.locator('#account-menu-toggle').click(); await page.locator('.account-popover').getByRole('button', { name, exact: true }).click() } else await page.locator('.navigation-rail').getByRole('button', { name, exact: true }).click() }
  try {
    await page.goto(origin); await button('Skip').click()
    await menu('Memory'); await row('Anna').waitFor()
    assert.equal(new URL(page.url()).pathname, '/memory')
    assert.deepEqual((await list.locator('h2').allInnerTexts()).filter(name => ['About you', 'Travel', 'People'].includes(name)), ['About you', 'Travel', 'People'])
    await fits('the list'); await shot('list')

    // Words from inside a note find it.
    await list.getByRole('searchbox').fill('river'); await settled(async () => await list.locator('.memory-row').count() === 1, 'one note is found')
    await row('Lisbon trip').getByText('Flight KM-41').waitFor(); await list.getByRole('searchbox').fill('')

    // A note is Markdown, and what other parts need cannot be deleted.
    await row('Anna').click(); await pane.locator('strong', { hasText: 'night trains' }).waitFor()
    assert.equal(await pane.locator('li').count(), 2); await fits('the note'); await shot('note')

    // The owner edits it here, and in a second window as well.
    await button('Edit note').click(); await editor(page).fill('Likes night trains and boats.')
    const second = await window()
    await second.goto(page.url()); await button('Edit note', second).click()
    await editor(second).fill('Likes night trains. Moved to **Leeds**.'); await button('Save', second).click()
    await second.locator('.memory-note strong', { hasText: 'Leeds' }).waitFor()
    await button('Save').click()
    await pane.getByRole('region', { name: 'Newer version' }).locator('strong', { hasText: 'Leeds' }).waitFor()
    assert.equal(await editor(page).inputValue(), 'Likes night trains and boats.')
    assert.match((await host.api('GET', at('people/anna.md'))).text, /Leeds/, 'nothing was replaced unseen')
    await fits('both versions'); await shot('versions')
    await editor(page).fill('Likes night trains and boats. Moved to Leeds.'); await button('Save my version').click()
    await pane.getByText('Likes night trains and boats. Moved to Leeds.').waitFor(); await pane.locator('form').waitFor({ state: 'detached' })
    assert.equal((await host.api('GET', at('people/anna.md'))).text, 'Likes night trains and boats. Moved to Leeds.')
    await settled(async () => await row('Anna').locator('small').innerText() === 'Likes night trains and boats. Moved to Leeds.', 'the list shows the new text')
    await second.reload(); await second.locator('.memory-note').getByText('Moved to Leeds').waitFor(); await second.close()

    // An edit that is not saved is still there after a look at another page.
    await button('Edit note').click(); await editor(page).fill('Half a thought'); await menu('Goals').catch(async error => { if (!phone) throw error; await page.keyboard.press('Escape'); await page.locator('.navigation-rail').getByRole('button', { name: 'Goals', exact: true }).click() })
    await page.goBack(); await settled(async () => await editor(page).inputValue() === 'Half a thought', 'the edit is kept'); await button('Discard changes').click()

    // Deleted, it stays away after a reload.
    await button('Delete note').click(); await page.locator('dialog[open]').getByText('What was said in your chats stays there').waitFor(); await shot('delete')
    await button('Delete', page.locator('dialog[open]')).click(); await row('Bo').waitFor()
    await settled(() => new URL(page.url()).search === '', 'the deleted note is closed'); assert.equal(await row('Anna').count(), 0)
    await page.reload(); await row('Bo').waitFor(); assert.equal(await row('Anna').count(), 0)
    assert.equal((await host.api('GET', '/v1/memory')).notes.some(note => note.path === 'people/anna.md'), false)

    // A reply tells which notes it had, and a note opens from there.
    if (phone) await page.locator('.navigation-rail').getByRole('button', { name: 'Chats' }).click(); else await page.goto(origin)
    if (phone) await page.locator('#chat-sidebar .chat-link').first().click()
    const field = page.locator('.composer textarea'), dialog = page.locator('dialog[open]')
    await field.fill('Where does Bo live?'); await button('Send message').click()
    const reply = page.locator('.assistant-message', { hasText: 'Bo lives in Porto.' })
    await reply.waitFor(); await host.idle(); await reply.hover(); await button('Why this?', reply).click()
    await dialog.getByText('Opened while answering').waitFor()
    assert.deepEqual(await dialog.locator('.why-title').allInnerTexts(), ['Bo', 'About you', 'Preferences everywhere'])
    await fits('the notes of a reply'); await shot('why')
    await button('Bo', dialog).click(); await pane.getByText('Lives in Porto.').waitFor(); await page.goBack()

    // What is not relevant is told to Kami, about that reply, and the rule it saves is on the page.
    await reply.hover(); await button('Why this?', reply).click(); await button('Not relevant here: Bo', dialog).click()
    await dialog.waitFor({ state: 'detached' }); await page.getByText('Understood, I leave Bo out of this.').waitFor()
    assert.match(script.dropped, /“Bo” \(people\/bo\.md\) is not relevant here\./)
    await page.locator('.user-message', { hasText: 'is not relevant here' }).locator('.message-quote', { hasText: 'Bo lives in Porto.' }).waitFor(); await shot('told')
    await menu('Memory'); await row('Preferences everywhere').click(); await pane.getByText('Leave Bo out when a trip is planned.').waitFor()
    assert.equal(await button('Delete note').count(), 0)

    // The settings keep the personality, and no second copy of the memory.
    await page.goto(origin + '/settings/personality'); await page.getByRole('radiogroup', { name: 'Check-ins' }).waitFor()
    assert.equal(await page.locator('.board-settings textarea').count(), 1)
    await page.locator('.board-settings textarea').fill('Calm and short.'); await button('Save').click(); await page.getByText('Saved', { exact: true }).waitFor()
    assert.equal((await host.api('GET', '/v1/board/settings')).personality, 'Calm and short.')
    assert.deepEqual(problems, []); assert.equal(script.failure, undefined)
  } catch (error) {
    await shot('failed').catch(() => {})
    console.error(width, page.url(), problems, script.failure, host.log().slice(-2500))
    throw new Error(width + ' px: ' + error.message, { cause: error })
  } finally { await context.close(); server.closeAllConnections(); server.close(); await host.stop(); model.closeAllConnections(); model.close() }
}

(async () => {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-memory-')), shots = process.argv[2]
  let browser
  try {
    const program = process.env.KAMI_SIM_HOST || path.join(await fs.realpath(work), 'host')
    if (!process.env.KAMI_SIM_HOST) execFileSync('go', ['build', '-buildvcs=false', '-tags', 'sim', '-o', program, './cmd/host'], { cwd: root, stdio: 'inherit' })
    if (shots) await fs.mkdir(shots, { recursive: true })
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const runs = await Promise.allSettled([1280, 390].map(async width => { await journey(browser, program, work, width, shots); console.log('PASS memory at ' + width) }))
    for (const run of runs) if (run.status === 'rejected') throw run.reason
  } finally { await browser?.close(); await fs.rm(work, { recursive: true, force: true }) }
})().catch(error => { console.error(error); process.exitCode = 1 })
