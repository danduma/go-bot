// The coding agents in the real app against the Host's own code, in a browser at both widths. agentsJourney.cjs
// plays the Host itself and covers more states; this one proves that the app and the Host understand each other.
// The Host is TestAgentsJourneyHost in internal/host, whose Codex plays recordings. No account or outside service is used.
// Run: node frontend/tests/agentsHostJourney.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const { spawn, execFileSync } = require('node:child_process')
const fs = require('node:fs/promises')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '..'), hostPackage = path.resolve(root, '../internal/host')

/** Starts a Host of its own for one browser. */
async function startHost(program, web, folder) {
  await fs.mkdir(folder)
  const child = spawn(program, ['-test.run', '^TestAgentsJourneyHost$', '-test.timeout', '10m'], { cwd: hostPackage, env: { ...process.env, KAMI_AGENTS_JOURNEY: web, TMPDIR: folder, GIN_MODE: 'release' } })
  let output = ''
  const ended = new Promise(resolve => child.once('exit', resolve))
  const address = await new Promise((resolve, reject) => {
    const hear = data => { output += data; const ready = /Journey Host ready: (\S+)/.exec(output); if (ready) resolve(ready[1]) }
    child.stdout.on('data', hear); child.stderr.on('data', hear)
    child.once('error', reject); ended.then(code => reject(new Error('the Host ended with ' + code + '\n' + output)))
  })
  const act = async (action, body) => {
    const response = await fetch(address + '/journey/' + action, body && { method: 'POST', body: JSON.stringify(body) }), answer = await response.json()
    assert.ok(response.ok, action + ': ' + JSON.stringify(answer))
    return answer
  }
  return { address, act, output: () => output, stop: async () => { child.kill('SIGTERM'); const code = await ended; assert.equal(code, 0, 'the Host ended with ' + code + '\n' + output) } }
}

async function run(browser, host, width, shots) {
  const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 900 } }), page = await context.newPage(), problems = []
  page.setDefaultTimeout(15_000)
  let waitingReads = 0
  page.on('request', request => { if (new URL(request.url()).pathname === '/v1/waiting') waitingReads++ })
  page.on('pageerror', error => problems.push(String(error)))
  page.on('console', message => { if (message.type() === 'error' && !/409 \(Conflict\)/.test(message.text())) problems.push(message.text() + ' ' + message.location().url) })
  await context.route(url => url.origin !== host.address, route => { problems.push('outside request ' + route.request().url()); return route.abort() })
  await page.addInitScript(() => localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'qa', appAccess: 'x' })))
  const button = (name, where = page) => where.getByRole('button', { name, exact: typeof name === 'string' })
  const settled = async (check, what) => { for (let left = 200; !await check(); left--) { assert.ok(left, 'not settled: ' + what); await page.waitForTimeout(50) } }
  const shot = async name => { if (shots) { await page.waitForTimeout(400); await page.screenshot({ path: path.join(shots, 'host-' + width + '-' + name + '.png') }) } }
  const fits = async what => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth || [...document.querySelectorAll('.transcript-scroll, .model-settings, dialog[open]')].some(item => item.scrollWidth > item.clientWidth + 1)), false, what + ' is wider than the screen')
  const card = job => page.getByRole('region', { name: job, exact: true })
  const say = async text => { await page.locator('.composer textarea').fill(text); await button('Send message').click() } // Waits until the chat is loaded.
  const tool = async (job, name, args) => { const { text, isError } = await host.act('tool', { job, tool: name, arguments: args }); assert.ok(!isError, name + ': ' + text) }
  const { main, other } = await host.act('ids')
  try {
    // The first account. The dialog is closed while Codex installs, and shows the code when it is opened again.
    await page.goto(host.address + '/settings/agents')
    await page.getByText('Kami needs at least one agent to do bigger work').waitFor()
    await button(/^Codex/).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText('Installing Codex…').waitFor()
    await button('Close', dialog).click(); await dialog.waitFor({ state: 'detached' })
    await page.getByText('Signing in…').waitFor()
    await host.act('let', { name: 'link' })
    await button('Add account').click()
    await dialog.getByText('ABCD-EFGH').waitFor(); await fits('the sign-in'); await shot('sign-in')
    await page.reload(); await button('Continue sign-in').click(); await dialog.getByText('ABCD-EFGH').waitFor()
    await host.act('page', { name: 'anna@example.invalid' })
    await dialog.getByText('Signed in.').waitFor(); await button('Done', dialog).click()
    await page.getByText('plus · Ready').waitFor()
    assert.equal(await page.getByRole('meter', { name: 'Codex · 5 hours' }).getAttribute('aria-valuenow'), '10')

    // The second does not work at first, so the bell asks for it, as often as the owner wants.
    await button('Add account').click(); await button(/^Codex/, dialog).click(); await dialog.getByText('ABCD-EFGH').waitFor()
    await host.act('page', { name: 'nobody' })
    await dialog.getByText('The page was closed.').waitFor(); await button('Done', dialog).click()
    const details = button('Details of Codex 2')
    const fromBell = async () => { await button('Waiting for you: 1').click(); await page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /Codex 2/ }).click() }
    await fromBell(); await settled(async () => await details.getAttribute('aria-expanded') === 'true', 'the bell opens the account')
    await details.click(); assert.equal(await details.getAttribute('aria-expanded'), 'false')
    await fromBell(); await settled(async () => await details.getAttribute('aria-expanded') === 'true', 'the bell opens the account again')
    await button('Sign in').click(); await dialog.getByText('ABCD-EFGH').waitFor()
    await host.act('page', { name: 'ben@example.invalid' })
    await dialog.getByText('Signed in.').waitFor(); await button('Done', dialog).click()
    await button('Waiting for you').waitFor()
    await button('Move Codex 2 up').click(); await page.getByText('1. Codex 2').waitFor()
    await button('Move Codex 2 down').click(); await page.getByText('2. Codex 2').waitFor()
    await fits('the accounts'); await shot('accounts')

    // Two tasks from the chat.
    await page.goto(host.address + '/')
    await say('Please do two things for my trip')
    const research = card('Researcher'), plan = card('Trip planner')
    await research.getByText('Trains to Lyon').waitFor(); await plan.getByText('plan.md').waitFor()
    await page.getByText('Two agents are on it.').waitFor()
    assert.equal(await page.locator('.agent-task').count(), 2)
    await tool('Researcher', 'start_helper', { name: 'Sorter', job: 'Data analyst', prompt: 'Sort the fares.' })
    await research.getByText('Data analyst').waitFor(); await research.getByText('sort fares.csv').waitFor()
    await button('Tasks running: 2').waitFor(); await fits('the chat'); await shot('tasks')

    // Telling Kami changes one of them. The Host saves the chat often meanwhile, which is nothing new for the bell.
    await page.waitForTimeout(500)
    const before = waitingReads
    await say('Let the researcher look at Geneva instead')
    await research.getByText('Trains to Geneva').waitFor(); await page.getByText('I told the researcher.').waitFor()
    await page.waitForTimeout(500)
    assert.equal(waitingReads - before, 0, 'reads of what waits, although nothing new waits')
    await tool('Researcher', 'send_message', { to: 'Sorter', message: 'Only the cheap ones.' })
    await button('Show the work', research).click(); await research.getByText('Now I look at Geneva.').waitFor()
    await research.getByText('Look at Geneva instead.').waitFor(); await research.getByText('Only the cheap ones.').waitFor()
    assert.doesNotMatch(await research.innerText(), /New external|Author:|User:|Assistant:|Updated instructions/)
    await fits('the log'); await shot('log')

    // The other one asks, while the owner is elsewhere.
    const chat = async id => { await page.goto(host.address + '/chat/' + id) }
    await chat(other); await page.getByText('The roses are fine.').waitFor()
    assert.equal(await page.locator('.agent-task').count(), 0)
    await tool('Trip planner', 'ask_kami', { question: 'Which day do you leave?' })
    await button('Waiting for you: 1').click(); await fits('the bell'); await shot('bell')
    await page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /Which day do you leave/ }).click()
    const question = page.locator('.workspace form[data-request]')
    await settled(() => question.evaluate(item => item.contains(document.activeElement)), 'focus on the question')
    await question.getByText('Friday').click(); await button('Send answer', question).click()
    await plan.getByText('departure.md').waitFor(); await button('Waiting for you').waitFor()

    // A second question, another chat and back, then a reload. Both still run.
    await tool('Trip planner', 'ask_kami', { question: 'Which day do you return?' })
    await button('Waiting for you: 1').waitFor()
    if (width > 760) { await page.locator('.rail-links > button').first().click() } else await page.locator('[aria-controls="chat-sidebar"]').locator('visible=true').first().click()
    await page.locator('.chat-row', { hasText: 'Kami' }).getByText('Answer needed').waitFor()
    await page.locator('.chat-link', { hasText: 'Garden' }).click(); await page.getByText('The roses are fine.').waitFor()
    await button('Tasks running: 2').click(); await page.getByRole('region', { name: 'Running tasks' }).getByRole('button', { name: /Researcher/ }).click()
    await question.getByText('Saturday').click(); await button('Send answer', question).click()
    await plan.getByText('return.md').waitFor()
    await page.reload()
    await research.getByText('Trains to Geneva').waitFor(); await plan.getByText('return.md').waitFor()
    await button('Tasks running: 2').waitFor()

    // The researcher wants to delete something. It happens once, after the owner allowed it.
    await chat(other); await page.getByText('The roses are fine.').waitFor()
    await tool('Researcher', 'connected_api', { connection: 'todoist', method: 'DELETE', url: 'https://api.todoist.com/api/v1/tasks/7', reason: 'Delete item 7' })
    assert.deepEqual(await host.act('changes') ?? [], [])
    await button('Waiting for you: 1').click(); await page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /Approval needed/ }).click()
    const request = page.locator('.workspace [data-request]', { hasText: 'Approval required' })
    await request.getByText(/tasks\/7/).first().waitFor()
    await settled(() => request.evaluate(item => item === document.activeElement), 'focus on the request')
    assert.ok(await button('Don’t allow', request).isVisible()); await fits('the request'); await shot('approval')
    await button('Allow once', request).click(); await request.waitFor({ state: 'detached' })
    await button('Waiting for you').waitFor()
    await settled(async () => (await host.act('changes') ?? []).length > 0, 'the change is made')
    assert.deepEqual(await host.act('changes'), ['DELETE /api/v1/tasks/7'])

    // An account that is in use is removed only after a second question.
    await page.goto(host.address + '/settings/agents'); await page.getByText('plus · Ready · Tasks running: 2').waitFor()
    await button('Details of Codex').click(); await button('Remove').click(); await button('Remove').click()
    await button('Stop them and remove').waitFor(); await button('Cancel').click()

    // Stop one, with its helper; the other finishes and shows its result.
    await chat(main)
    await button('Stop', research).click(); await research.getByText('Stopped').first().waitFor()
    await button('Tasks running: 1').waitFor()
    await host.act('let', { name: 'finish' })
    await plan.getByText('Done', { exact: true }).waitFor(); await button('Show the result', plan).click()
    await plan.getByText('Leave on Friday at 9.').waitFor()
    await page.getByText('The plan is ready.').waitFor()
    assert.equal(await page.getByRole('button', { name: /^Tasks running/ }).count(), 0)
    await fits('the result'); await shot('result')

    // A sign-in that Kami begins is a card in the chat, and stays there.
    // It goes on when the reply is stopped. The code then comes with no other change in the chat, which must still follow the card.
    await host.act('hold', { name: 'link' })
    await say('Sign in to one more Codex account')
    const login = card('Sign in to Codex')
    await login.getByText('Installing Codex…').waitFor(); await button('Stop generating').click(); await button('Stop generating').waitFor({ state: 'detached' }); await page.waitForTimeout(500)
    await host.act('let', { name: 'link' }); await login.getByText('ABCD-EFGH').waitFor()
    await settled(async () => {
      const box = await login.boundingBox(), input = await page.locator('.chat-input').boundingBox()
      return box.y + box.height <= input.y
    }, 'the whole sign-in card in view')
    await fits('the sign-in card'); await shot('sign-in-card')
    await host.act('page', { name: 'carla@example.invalid' }); await login.getByText('Signed in.').waitFor()
    await page.reload(); await login.getByText('Signed in.').waitFor()
    assert.deepEqual(problems, [])
  } catch (error) {
    if (shots) await page.screenshot({ path: path.join(shots, 'host-' + width + '-failed.png') })
    console.error(width, problems, host.output().slice(-4000))
    throw error
  } finally { await context.close() }
}

async function journey() {
  // Sockets allow few characters, so not the usual temporary folder.
  const work = await fs.mkdtemp('/tmp/kami-journey-'), shots = process.argv[2], hosts = []
  let browser
  try {
    const program = path.join(work, 'host.test'), web = path.join(work, 'dist')
    execFileSync('go', ['test', '-c', '-o', program, '.'], { cwd: hostPackage, stdio: 'inherit' })
    const { build } = await import(pathToFileURL(path.join(await fs.realpath(path.join(root, 'node_modules')), 'vite/dist/node/index.js')))
    await build({ configFile: false, logLevel: 'error', root, build: { outDir: web, emptyOutDir: true, minify: false } })
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    for (const width of [1280, 390]) {
      const host = await startHost(program, web, path.join(work, String(width)))
      hosts.push(host)
      await run(browser, host, width, shots); console.log('agents journey with the Host passed at ' + width)
    }
  } finally {
    await browser?.close()
    try { for (const host of hosts) await host.stop() } finally { await fs.rm(work, { recursive: true, force: true }) }
  }
}
journey().catch(error => { console.error(error); process.exitCode = 1 })
