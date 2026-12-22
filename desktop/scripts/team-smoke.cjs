// Real Team files + NativeHost adapter; deterministic model, no credentials.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { spawn, execFileSync } = require('node:child_process')
const { createInterface } = require('node:readline')
const { chromium, _electron } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), temp = await fs.mkdtemp(path.join(os.tmpdir(), 'team-smoke-'))
  const output = path.join(root, 'test-results/team'), native = process.env.TEAM_NATIVE_DESKTOP === '1'
  await fs.mkdir(output, { recursive: true })
  const binary = process.env.TEAM_FIXTURE_BINARY || path.join(temp, 'teamfixture')
  if (!process.env.TEAM_FIXTURE_BINARY) execFileSync('go', ['build', '-o', binary, './internal/testsupport/teamfixture'], { cwd: root, stdio: 'pipe' })
  const backend = spawn(binary, ['--data-root', path.join(temp, 'data')], { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] })
  let diagnostics = ''; backend.stderr.on('data', data => { diagnostics += data })
  const origin = await new Promise((resolve, reject) => {
    const reader = createInterface({ input: backend.stdout }), timer = setTimeout(() => reject(new Error('Team fixture did not start: ' + diagnostics)), 20000)
    reader.once('line', line => { clearTimeout(timer); reader.close(); try { resolve(JSON.parse(line).origin) } catch (error) { reject(error) } })
    backend.once('exit', code => { clearTimeout(timer); reject(new Error('Team fixture exited: ' + code + ' ' + diagnostics)) })
  })
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist'), teamBackend: origin })
  let browser, app, page
  const errors = [], mode = native ? 'desktop' : 'web'
  try {
    if (native) {
      app = await _electron.launch({ args: [path.join(root, 'desktop')], env: { ...process.env, GOBOT_DESKTOP_USER_DATA: path.join(temp, 'profile'), GOBOT_DESKTOP_CONTROLLER: fixture.origin } })
      page = await app.firstWindow(); await app.evaluate(({ BrowserWindow }) => { const window = BrowserWindow.getAllWindows()[0]; window.setContentSize(1360, 900); window.setFocusable(false) })
      await page.evaluate(() => localStorage.setItem('go-bot.desktop-language', 'en')); await page.reload()
    } else {
      browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true })
      page = await browser.newPage({ viewport: { width: 1360, height: 900 }, locale: 'en-US' }); await page.goto(fixture.origin)
    }
    page.setDefaultTimeout(15000); page.on('pageerror', error => errors.push(error.message))
    await page.emulateMedia({ reducedMotion: 'reduce' })
    const login = async () => { await page.getByLabel('Account name', { exact: true }).fill('desktop-fixture'); await page.getByRole('button', { name: 'Open account', exact: true }).click() }
    await login(); await page.getByRole('button', { name: 'Teams', exact: true }).click()
    await page.getByRole('heading', { name: 'Your first team', exact: true }).waitFor()
    await page.getByRole('button', { name: 'Team actions', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Create team', exact: true }).click()
    await page.getByRole('dialog').getByLabel('Team name', { exact: true }).fill('Design team')
    await page.getByRole('dialog').getByRole('button', { name: 'Create team', exact: true }).click()
    await page.getByRole('heading', { name: 'Design team', exact: true }).waitFor()
    async function addBot(name, identity) {
      await page.getByRole('button', { name: 'Add member', exact: true }).first().click()
      const dialog = page.getByRole('dialog'); await dialog.getByLabel('Bot name', { exact: true }).fill(name); await dialog.getByLabel('Title', { exact: true }).fill('Design reviewer'); await dialog.getByLabel('Identity', { exact: true }).fill(identity)
      await dialog.getByRole('button', { name: 'Add member', exact: true }).click(); await dialog.waitFor({ state: 'hidden' })
      await page.locator('.teams-member').filter({ hasText: name }).waitFor()
    }
    await addBot('Reviewer', 'Review the design and identify risks.')
    const teamList = await (await fetch(origin + '/v1/teams')).json(), teamId = teamList.teams[0].id
    let view = await (await fetch(origin + '/v1/teams/' + teamId)).json()
    const reviewer = view.bots.find(row => row.name === 'Reviewer')

    await page.locator('.team-flow-panel').waitFor()
    assert.equal(await page.locator('.team-flow-particle').count(), 0, 'opening an idle group does not animate invented transfers')

    // Teams and Spaces are workspaces, not settings tabs. Preserve the return
    // destination and browser history when entering settings from either one.
    const settingsButton = page.locator('.navigation-rail').getByRole('button', { name: 'Settings', exact: true })
    const teamURL = page.url()
    await settingsButton.click()
    await page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('button', { name: 'Models', exact: true }).waitFor()
    if (!native) {
      assert.equal(new URL(page.url()).pathname, '/settings/models')
      await page.goBack()
      await page.getByRole('heading', { name: 'Design team', exact: true }).waitFor()
      assert.equal(page.url(), teamURL)
      await page.goForward()
      await page.getByRole('navigation', { name: 'Settings', exact: true }).waitFor()
    }
    await page.locator('.settings-back').click()
    await page.getByRole('heading', { name: 'Design team', exact: true }).waitFor()
    assert.equal(page.url(), teamURL)
    await page.locator('.navigation-rail').getByRole('button', { name: 'Spaces', exact: true }).click()
    const spaceURL = page.url()
    await page.locator('.app-spaces').waitFor()
    await settingsButton.click()
    await page.getByRole('navigation', { name: 'Settings', exact: true }).waitFor()
    await page.locator('.settings-back').click()
    await page.locator('.app-spaces').waitFor()
    assert.equal(page.url(), spaceURL)
    await page.locator('.navigation-rail').getByRole('button', { name: 'Teams', exact: true }).click()
    await page.getByRole('heading', { name: 'Design team', exact: true }).waitFor()
    assert.equal(fixture.records.filter(row => row.path === '/v1/host/stream').length, 1, 'navigation reuses the account Host SSE')
    assert.equal(fixture.records.some(row => /^\/v1\/teams\/[^/]+\/events$/.test(row.path)), false, 'Team pages never open a separate SSE')
    const composer = page.locator('.teams-workspace').getByLabel('Message', { exact: true })
    await composer.fill('@')
    await page.getByRole('listbox', { name: 'Mention a member', exact: true }).waitFor()
    await composer.press('Escape')
    await page.getByRole('listbox', { name: 'Mention a member', exact: true }).waitFor({ state: 'hidden' })
    await composer.fill('@')
    await composer.dispatchEvent('compositionstart')
    await page.getByRole('listbox', { name: 'Mention a member', exact: true }).waitFor({ state: 'hidden' })
    await composer.press('Enter')
    assert.equal(await page.locator('.team-message').count(), 0, 'IME confirmation never sends a message')
    await composer.dispatchEvent('compositionend')
    await composer.fill('@Re')
    await composer.press('Enter')
    assert.match(await composer.inputValue(), /^@Reviewer /)
    assert.equal(await page.locator('.team-message').count(), 0, 'Enter selects a mention before sending')
    // Observe the whole execution, including frames too short for a snapshot.
    await page.evaluate(() => {
      window.teamProcessCards = 0
      window.teamProcessObserver = new MutationObserver(records => {
        for (const record of records) for (const node of record.addedNodes) {
          if (node.nodeType === 1 && (node.matches('.team-live-message, .team-run') || node.querySelector('.team-live-message, .team-run'))) window.teamProcessCards++
        }
      })
      window.teamProcessObserver.observe(document.querySelector('.teams-messages'), { childList: true, subtree: true })
    })
    await composer.pressSequentially('Review the initial plan.')
    assert.equal(await composer.inputValue(), '@Reviewer Review the initial plan.', 'typing after a mention keeps the caret in place')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 1)
    assert.match(await page.locator('.team-message-bot').innerText(), /Review the design and identify risks/)
    assert.equal(await page.evaluate(() => window.teamProcessCards), 0, 'group execution never adds process cards or interim output')
    await addBot('Writer', 'Write a concise implementation proposal.')
    await composer.fill('@Reviewer ')
    await page.getByRole('listbox').getByRole('option', { name: /Reviewer/ }).click()
    await page.waitForFunction(() => document.querySelector('.team-mention-summary')?.textContent.includes('@Reviewer'))
    await composer.fill('@')
    await page.getByRole('listbox').waitFor()
    await page.screenshot({ path: path.join(output, mode + '-mentions.png') })
    await composer.fill('@Rev')
    await page.getByRole('listbox').getByRole('option', { name: /Reviewer/ }).click()
    await composer.pressSequentially('@Wri')
    await page.getByRole('listbox').getByRole('option', { name: /Writer/ }).click()
    await page.waitForFunction(() => document.querySelector('.team-mention-summary')?.textContent.includes('@Reviewer @Writer'))
    assert.match(await page.locator('.team-mention-summary').innerText(), /@Reviewer @Writer/)
    await composer.fill('')
    assert.equal(await page.locator('.team-mention-summary').count(), 0)
    await composer.fill('@')
    assert.equal(await page.getByRole('listbox').getByRole('option', { name: /All members/ }).count(), 0)
    await page.getByRole('listbox').getByRole('option', { name: /Reviewer/ }).click()
    await composer.pressSequentially('@Wri')
    await page.getByRole('listbox').getByRole('option', { name: /Writer/ }).click()
    await page.emulateMedia({ reducedMotion: 'no-preference' })
    await composer.pressSequentially('Discuss the revised plan together.')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 3)
    await page.waitForFunction(() => document.querySelectorAll('.team-flow-particle mpath').length > 0)
    const movingOnSpokes = await page.locator('.team-flow-connections').evaluate(async svg => {
      const particles = [...svg.querySelectorAll('.team-flow-particle')]
      const origins = particles.map(p => {const m=p.getCTM();return {x:m.e,y:m.f}})
      await new Promise(resolve=>setTimeout(resolve,200))
      return { reused:particles.every(p=>document.getElementById(p.querySelector('mpath').getAttribute('href').slice(1))?.classList.contains('team-flow-spoke')), moving:particles.some((p,i)=>{const m=p.getCTM();return Math.hypot(m.e-origins[i].x,m.f-origins[i].y)>1}) }
    })
    assert.ok(movingOnSpokes.reused && movingOnSpokes.moving, 'particles actually move on fixed spokes')
    await page.waitForFunction(() => document.querySelectorAll('.team-flow-particle').length === 0)
    const finished = await page.locator('.team-flow-spoke').count()
    await page.waitForTimeout(300)
    assert.equal(await page.locator('.team-flow-particle').count(),0,'completed transfers do not loop or restart on refresh')
    assert.equal(await page.locator('.team-flow-spoke').count(),finished,'finishing animations preserves fixed lines')

    await page.getByRole('button', { name: /Team group/ }).click()
    assert.equal(await page.locator('.team-message-bot').count(), 3, 'selecting the current conversation preserves its public messages')
    await page.waitForFunction(() => [...document.querySelectorAll('.team-message-bot .team-bot-avatar img')].every(img => img.complete && img.naturalWidth > 0))
    const layout = await page.evaluate(() => {
      const user = document.querySelector('.team-message-user'), bot = document.querySelector('.team-message-bot')
      const rect = el => el.getBoundingClientRect()
      return { userRight: Math.abs(rect(user.querySelector('.team-message-bubble')).right - rect(user).right) < 2, userBubble: !!user.querySelector('.team-message-bubble'), botBubble: !!bot.querySelector('.team-message-bubble'), botAvatar: !!bot.querySelector('.team-bot-avatar img'), botName: bot.querySelector('.team-message-heading strong').textContent, inBounds: [...document.querySelectorAll('.team-message-bubble')].every(el => rect(el).right <= innerWidth && rect(el).left >= 0) }
    })
    assert.equal(await page.getByRole('combobox', { name:'Ask a Bot to continue' }).count(), 0)
    assert.equal(await page.locator('.team-message-user .team-message-heading strong').count(), 0, 'user bubbles have no author label')
    assert.equal(layout.userRight, true); assert.equal(layout.userBubble, true); assert.equal(layout.botBubble, true); assert.equal(layout.botAvatar, true); assert.ok(layout.botName); assert.equal(layout.inBounds, true)
    await page.locator('.team-flow-recent li').first().waitFor()
    assert.ok(await page.locator('.team-flow-recent').innerText().then(text => text.includes('Reviewer')))
    const flowLayout = await page.locator('.team-flow-map').evaluate(map => {
      const point = selector => { const r = map.querySelector(selector).getBoundingClientRect(); return { x:r.x+r.width/2, y:r.y+r.height/2 } }
      return { me:point('.node-user'), room:point('.node-room'), agents:[...map.querySelectorAll('.node-coordinator,.node-bot')].map(el=>{ const r=el.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2} }) }
    })
    assert.ok(flowLayout.me.x < flowLayout.room.x)
    assert.ok(flowLayout.agents.every(node=>node.x > flowLayout.room.x))
    assert.equal(new Set(flowLayout.agents.map(node=>node.x)).size,1)
    assert.ok(flowLayout.agents.slice(1).every((node,index)=>node.y>flowLayout.agents[index].y))
    const fixedSpokes = page.locator('.team-flow-connections > path.team-flow-spoke')
    assert.equal(await fixedSpokes.count(), 4, 'me, coordinator and each member have exactly one fixed spoke')
    assert.equal(await page.locator('.team-flow-transfer path').count(), 0, 'messages never overlay extra lines')
    await page.screenshot({ path: path.join(output, mode + '-group.png') })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    const beforePrivate = await (await fetch(origin + '/v1/teams/' + teamId)).json()
    assert.equal(beforePrivate.conversations.length, 1, 'adding members only creates membership, never private conversations')
    await page.getByRole('button', { name: 'New private chat', exact: true }).click()
    let picker = page.getByRole('dialog')
    await picker.getByRole('heading', { name: 'New private chat', exact: true }).waitFor()
    assert.equal(await picker.getByLabel('Bot name', { exact: true }).count(), 0, 'private chat picker does not create a Bot')
    assert.equal(await picker.getByRole('button', { name: /^Start private chat:/ }).count(), 2)
    await page.screenshot({ path: path.join(output, mode + '-private-picker.png') })
    await picker.press('Escape')
    await picker.waitFor({ state: 'hidden' })
    const afterCancel = await (await fetch(origin + '/v1/teams/' + teamId)).json()
    assert.equal(afterCancel.conversations.length, 1, 'cancelling the member picker creates nothing')
    await page.getByRole('button', { name: 'New private chat', exact: true }).click()
    picker = page.getByRole('dialog')
    await picker.getByRole('button', { name: 'Start private chat: Reviewer', exact: true }).click()
    await page.getByRole('heading', { name: 'Reviewer', exact: true }).waitFor()
    assert.equal(await page.locator('.team-flow-panel').count(), 0, 'private chats have no collaboration panel')
    assert.equal(await page.locator('.team-message').count(), 0)
    await page.locator('.teams-workspace').getByLabel('Message', { exact: true }).fill('This is a private question.')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 1)
    assert.equal(await page.getByText('Review the initial plan.', { exact: true }).count(), 0)
    assert.ok(await page.evaluate(() => window.teamProcessCards) > 0, 'private chats retain live execution display')
    await page.evaluate(() => window.teamProcessObserver.disconnect())
    await page.screenshot({ path: path.join(output, mode + '-private.png') })
    await page.getByRole('button', { name: 'Edit Bot: Reviewer', exact: true }).first().click()
    await page.getByRole('dialog').getByLabel('Identity', { exact: true }).fill('A concise reviewer.')
    await page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }).click()
    await page.getByRole('dialog').waitFor({ state: 'hidden' })
    await page.locator('.teams-workspace').getByLabel('Message', { exact: true }).fill('Continue our private discussion.')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 2)
    assert.match(await page.locator('.team-message-bot').last().innerText(), /A concise reviewer/)
    await page.getByRole('button', { name: 'Edit Bot: Reviewer', exact: true }).first().click()
    await page.getByRole('dialog').getByRole('button', { name: /New execution context/ }).click()
    await page.getByRole('dialog').waitFor({ state: 'hidden' })
    await page.locator('.teams-workspace').getByLabel('Message', { exact: true }).fill('Start with a fresh execution context.')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 3)


    await page.locator('.teams-workspace input[type=file]').setInputFiles({ name: 'team-note.txt', mimeType: 'text/plain', buffer: Buffer.from('public team attachment') })
    await page.locator('.teams-uploaded').getByText('team-note.txt', { exact: true }).waitFor()
    assert.equal(fixture.records.filter(row => row.path === '/v1/attachments' && row.method === 'POST').length,0,'attachment is uploaded only when sending the message')
    if (!native) {
      const composer = page.locator('.teams-workspace').getByLabel('Message', { exact: true })
      await composer.fill('Read the attached notes.')
      const endpoint = '**/v1/teams/**/messages'
      await page.route(endpoint, route => route.request().method() === 'POST' ? route.fulfill({status:503,contentType:'application/json',body:'{"error":"engine_unavailable"}'}) : route.continue())
      await page.getByRole('button', { name: 'Send message', exact: true }).click()
      await page.getByText('Sending could not be confirmed. Check the conversation before sending again.', {exact:true}).waitFor()
      assert.equal(await composer.inputValue(),'Read the attached notes.','failed send retains the draft')
      await page.locator('.teams-uploaded').getByText('team-note.txt', {exact:true}).waitFor()
      await page.unroute(endpoint)
    }
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 4)
    await page.locator('.chat-file').filter({ hasText: 'team-note.txt' }).waitFor()
    await page.reload()
    await page.getByRole('heading', { name: 'Design team', exact: true }).waitFor()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 3)


    assert.equal(await page.locator('.team-run').count(), 0, 'reopening shows persisted public replies without old process replay')
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false)
    if (!native) {
      await page.getByRole('button', { name: 'Switch to dark theme', exact: true }).click()
      await page.screenshot({ path: path.join(output, 'web-dark.png') })
      await page.setViewportSize({ width: 390, height: 844 })
      assert.equal(await page.locator('.teams-sidebar').isVisible(), true)
      await page.screenshot({ path: path.join(output, 'web-mobile-list.png') })
      await page.getByRole('button', { name: /Team group/ }).click()
      await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 3)


      assert.equal(await page.locator('.teams-chat').isVisible(), true)
      assert.equal(await page.locator('.teams-sidebar').isVisible(), false)
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false)
      await page.screenshot({ path: path.join(output, 'web-mobile-group.png') })
      assert.equal(await page.locator('.team-flow-panel').isVisible(), false, 'narrow screens keep the panel collapsed')
      await page.getByRole('button', { name: 'Show collaboration', exact: true }).click()
      await page.locator('.team-flow-panel').waitFor({ state: 'visible' })
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false)
      await page.locator('.team-flow-panel').getByRole('button', { name: 'Hide collaboration', exact: true }).click()
      await composer.fill('@')
      const menu = page.getByRole('listbox', { name: 'Mention a member', exact: true })
      await menu.waitFor()
      const box = await menu.boundingBox()
      assert.ok(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= 390)
      await page.screenshot({ path: path.join(output, 'web-mobile-mentions.png') })
    }
    view = await (await fetch(origin + '/v1/teams/' + teamId)).json()
    assert.equal(view.bots.length, 2); assert.equal(view.conversations.length, 2)
    const ownership = await fs.readdir(path.join(temp, 'data/.dsh/storages/session-metadata'))
    assert.equal(ownership.length, 4, 'group members, private chat and explicit reset have distinct persistent sessions')
    assert.deepEqual((await Promise.all(ownership.map(async name=>JSON.parse(await fs.readFile(path.join(temp,'data/.dsh/storages/session-metadata',name),'utf8')).ownerScope))).sort(),['team','team','team-direct','team-direct'].map(scope=>scope+':'+teamId).sort())

    // Leaving the Team page keeps both execution and the account stream alive.
    if (!await settingsButton.isVisible()) await page.getByRole('button', { name: 'Account actions', exact: true }).click()
    await settingsButton.click()
    await page.getByRole('navigation', { name: 'Settings', exact: true }).waitFor()
    const groupId = view.conversations.find(row => row.kind === 'group').id
    const background = await (await fetch(origin + '/v1/teams/' + teamId + '/conversations/' + groupId + '/messages', { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({content:[{type:'text',text:'Continue while Settings is open.'}],targets:[reviewer.id]}) })).json()
    const deadline = Date.now() + 10000
    for (;;) {
      view = await (await fetch(origin + '/v1/teams/' + teamId)).json()
      if (view.runs.find(row => row.id === background.runs[0])?.status === 'completed') break
      assert.ok(Date.now() < deadline, 'background Team execution did not complete')
      await new Promise(resolve => setTimeout(resolve, 30))
    }
    await page.locator('.settings-back').click()
    await page.waitForFunction(() => document.querySelectorAll('.team-message-bot').length === 4)
    assert.equal(fixture.records.filter(row => row.path === '/v1/host/stream').length, 2, 'only full reload reconnected the account stream')

    if (!native) await page.setViewportSize({ width: 1360, height: 900 })
    // Cancellation remains an engine fact, without a group cancellation banner.
    const cancelledAttempt = await (await fetch(origin + '/v1/teams/' + teamId + '/conversations/' + groupId + '/messages', { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({content:[{type:'text',text:'fixture-cancelled-run'}],targets:[]}) })).json()
    const cancelledResponse = await fetch(origin + '/v1/teams/' + teamId + '/runs/' + cancelledAttempt.runs[0] + '/cancel', {method:'POST'})
    assert.equal(cancelledResponse.status,202)
    for (let attempt=0;attempt<100;attempt++) {
      view=await (await fetch(origin+'/v1/teams/'+teamId)).json()
      if (view.runs.find(row=>row.id===cancelledAttempt.runs[0])?.status==='cancelled') break
      await new Promise(resolve=>setTimeout(resolve,30))
    }
    assert.equal(view.runs.find(row=>row.id===cancelledAttempt.runs[0])?.status,'cancelled')
    const cancelledNotice=page.getByRole('alert').filter({hasText:'Cancelled'})
    await cancelledNotice.waitFor()
    await cancelledNotice.waitFor({state:'hidden',timeout:4500})
    await page.reload();
    await page.getByText('fixture-cancelled-run',{exact:true}).waitFor()
    assert.equal(await page.getByRole('button',{name:'Stop collaboration',exact:true}).count(),0)
    assert.equal(await page.locator('.team-group-feedback').count(),0,'cancelled executions stay out of group feedback after reopen')

    // A real NativeHost terminal failure reaches the public API and the UI.
    if (!native) await page.setViewportSize({ width: 1360, height: 900 })
    await addBot('Auth check', 'fixture-authentication-failure')
    await composer.fill('@Auth')
    await page.getByRole('listbox').getByRole('option', { name: /Auth check/ }).click()
    await composer.pressSequentially('Verify authentication failure.')
    await page.getByRole('button', { name: 'Send message', exact: true }).click()
    await page.getByRole('alert').filter({ hasText: 'Engine authentication failed.' }).waitFor()
    assert.equal(await page.locator('.teams-messages [role=alert], .teams-messages .team-message-feedback').count(), 0, 'group failure diagnostics stay outside the public transcript')
    view = await (await fetch(origin + '/v1/teams/' + teamId)).json()
    const failed = view.runs.find(row => row.failure?.code === 'authentication_required')
    assert.equal(failed.status, 'failed'); assert.equal(failed.failureStage, 'execute')
    assert.equal(JSON.stringify(failed).includes('private-upstream-diagnostic'), false)
    await page.screenshot({ path: path.join(output, mode + '-engine-failure.png') })
    await page.getByRole('alert').filter({hasText:'Engine authentication failed.'}).waitFor({state:'hidden',timeout:4500})
    await page.reload();
    await page.getByRole('heading',{name:'Design team',exact:true}).waitFor()
    assert.equal(await page.locator('.team-group-feedback').count(),0,'historical failed runs never recreate notifications')

    // Native coordinator present is displayed directly and survives a full reopen.
    await composer.fill('fixture-present');await page.getByRole('button',{name:'Send message',exact:true}).click()
    await page.locator('.team-message-coordinator .chat-file').filter({hasText:'report.txt'}).waitFor()
    await page.locator('.team-message-coordinator .chat-image').waitFor()
    assert.equal(await page.locator('.team-message-coordinator .team-message-bubble').count(),0,'native presentations have no outer message bubble')
    await page.locator('.team-message-coordinator .chat-image-button').click()
    await page.getByRole('dialog',{name:'Image preview',exact:true}).waitFor()
    await page.getByRole('button',{name:'Close image',exact:true}).click()
    const presented=await (await fetch(origin+'/v1/teams/'+teamId+'/conversations/'+groupId+'/presentations')).json()
    assert.equal(presented.presentations.length,1)
    const presentation=presented.presentations[0]
    const file= presentation.event.data.message.blocks.find(row=>row.name==='report.txt')
    const image= presentation.event.data.message.blocks.find(row=>row.name==='preview.png')
    const base='/v1/teams/'+teamId+'/conversations/'+groupId+'/sessions/'+presentation.sessionId
    const report=await page.evaluate(async ({base,path})=>{const r=await fetch(base+'/files/content?path='+encodeURIComponent(path),{headers:{'X-User-ID':'desktop-fixture'}});return {status:r.status,text:await r.text()}},{base,path:file.file.path})
    assert.deepEqual(report,{status:200,text:'Verified Team report'})
    const nativeMessages=await (await fetch(origin+'/v1/teams/'+teamId+'/conversations/'+groupId+'/messages')).json()
    assert.equal(nativeMessages.messages.some(row=>row.sender.kind==='coordinator'),false,'present is never inserted as a Team message')
    await assert.rejects(fs.stat(path.join(temp,'data/.dsh/teams',teamId,'assets')),error=>error.code==='ENOENT')
    await page.reload();await page.locator('.team-message-coordinator .chat-file').filter({hasText:'report.txt'}).waitFor()
    assert.equal(await page.locator('.team-message-coordinator .chat-file').filter({hasText:'report.txt'}).count(),1)
    await page.screenshot({path:path.join(output,mode+'-coordinator-present.png')})

    // Two ordinary uploads share one message and the native attachment stores.
    const png=Buffer.from(await (await fetch(origin+base+'/files/content?path='+encodeURIComponent(image.file.path))).arrayBuffer())
    await page.locator('.teams-workspace input[type=file]').setInputFiles({name:'notes.txt',mimeType:'text/plain',buffer:Buffer.from('Uploaded user notes')})
    await page.locator('.teams-uploaded').getByText('notes.txt',{exact:true}).waitFor()
    await page.locator('.teams-workspace input[type=file]').setInputFiles({name:'user-image.png',mimeType:'image/png',buffer:png})
    await page.locator('.teams-uploaded').getByText('user-image.png',{exact:true}).waitFor()
    await composer.fill('@Re');await page.getByRole('listbox').getByRole('option',{name:/Reviewer/}).click();await composer.pressSequentially('Read the attached files.')
    await page.getByRole('button',{name:'Send message',exact:true}).click()
    await page.locator('.team-message-user .chat-file').filter({hasText:'notes.txt'}).waitFor()
    await page.locator('.team-message-user .chat-image').waitFor()
    const uploaded=await (await fetch(origin+'/v1/teams/'+teamId+'/conversations/'+groupId+'/messages')).json()
    assert.equal(uploaded.messages.filter(row=>row.sender.kind==='user').at(-1).content.filter(row=>row.resource).length,2)
    assert.equal(fixture.records.some(row=>/^\/v1\/teams\/[^/]+\/assets/.test(row.path)),false)
    await page.screenshot({path:path.join(output,mode+'-native-uploads.png')})

    // Private native present belongs to that Bot's private view, never the group.
    await page.locator('.teams-private-conversation button').first().click()
    await composer.fill('fixture-present');await page.getByRole('button',{name:'Send message',exact:true}).click()
    await page.locator('.team-message-bot .chat-file').filter({hasText:'report.txt'}).waitFor()
    assert.equal(await page.locator('.team-presentation-content').count(),1)
    await page.locator('.team-message-bot .chat-image-button').click();await page.getByRole('dialog',{name:'Image preview',exact:true}).waitFor();await page.getByRole('button',{name:'Close image',exact:true}).click()
    await page.getByRole('button',{name:/Team group/}).click()
    assert.equal(await page.locator('.team-message-coordinator .chat-file').filter({hasText:'report.txt'}).count(),1)
    assert.equal(await page.locator('.team-message-bot .chat-file').count(),0,'private products never enter the group')
    assert.equal(errors.length, 0, errors.join('\n'))
    console.log('PASS ' + mode + ': create Team, dynamic Bots, plain identity edits, independent group replies, isolated private chat, persisted reopen and layouts')
  } catch (error) {
    if (page) console.error('UI state:', await page.evaluate(() => ({ url:location.href, messages:document.querySelectorAll('.team-message-bot').length, conversation:document.querySelector('.teams-messages')?.dataset.conversationId, notices:[...document.querySelectorAll('[role=alert]')].map(el=>el.textContent) })))
    if (page) await page.screenshot({ path: path.join(output, mode + '-failure.png') }).catch(() => {})
    throw error
  } finally {
    if (app) {
      // Active protocol/SSE requests can keep Electron's graceful quit pending.
      // Assertions are complete; explicitly exit this isolated test process.
      const closed = new Promise(resolve => app.process().once('exit', resolve))
      await app.evaluate(({ app }) => { setTimeout(() => app.exit(0), 0) }).catch(() => {})
      await closed
    }
    if (browser) await browser.close(); await fixture.close()
    const exit = new Promise(resolve => backend.once('exit', resolve)); backend.kill('SIGTERM'); await exit
    await fs.rm(temp, { recursive: true, force: true })
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
