// Real Team files + NativeHost adapter; deterministic model, no credentials.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { spawn, execFileSync } = require('node:child_process')
const { createInterface } = require('node:readline')
const { chromium, _electron } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { verifyTeamClipboard } = require('./team-clipboard-check.cjs')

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
  const teamJSONOverrides=new Map()
  const fixture = await startFixture({ teamJSONOverrides, webRoot: path.join(root, 'frontend/dist'), teamBackend: origin })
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
    async function api(pathname,body){const response=await fetch(origin+pathname,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});assert.ok(response.ok,await response.clone().text());return response.json()}
    const alpha=await api('/v1/teams',{name:'Alpha team',bots:[{name:'Alpha',title:'Writer',identity:'Write clearly.',engineRef:'native-default'}]})
    const beta=await api('/v1/teams',{name:'Beta team',bots:[{name:'Beta',title:'Reviewer',identity:'Review carefully.',engineRef:'native-default'}]})
    teamJSONOverrides.set('/v1/teams',{teams:[{...alpha.team,id:'11111111-1111-4111-8111-111111111111',name:'Unavailable team',unavailable:true},alpha.team,beta.team]})
    const catalogReads=fixture.records.filter(row=>row.path==='/v1/teams'&&row.method==='GET').length
    await fetch(origin+'/v1/teams/'+alpha.team.id,{method:'PATCH',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:'Updated Alpha'})})
    await page.waitForFunction(()=>document.querySelectorAll('.teams-picker option').length===2)
    await page.waitForTimeout(150)
    assert.ok(fixture.records.filter(row=>row.path==='/v1/teams'&&row.method==='GET').length>catalogReads)
    assert.equal(await page.getByRole('combobox',{name:'Choose team',exact:true}).locator('option').filter({hasText:'Unavailable team'}).count(),0,'legacy Host placeholders are excluded from selectors')
    await page.getByRole('combobox',{name:'Choose team',exact:true}).selectOption(beta.team.id)
    await page.getByRole('heading',{name:'Beta team',exact:true}).waitFor()
    await require('./team-sidebar-check.cjs').verifyTeamSidebar(page)
    await verifyTeamClipboard(page, fixture, 'group')
    const chat=await api('/v1/teams/'+beta.team.id+'/conversations',{botId:beta.bots[0].id})
    const history=Array.from({length:90},(_,i)=>({id:'history-'+i,seq:String(i+1),at:new Date(1760000000000+i*1000).toISOString(),sender:{kind:i%2?'bot':'user',id:i%2?beta.bots[0].id:'user',name:i%2?'Beta':'User',title:i%2?'Reviewer':''},content:[{type:'text',text:'History row '+i+' with enough content to check the retained scroll position.'}],targets:[]}))
    teamJSONOverrides.set('/v1/teams/'+beta.team.id+'/conversations/'+chat.id+'/messages',{messages:history,before:''})
    await page.locator('.teams-private-conversation').getByRole('button',{name:/Beta/}).click()
    await page.getByRole('heading',{name:'Beta',exact:true}).waitFor()
    await page.waitForFunction(()=>document.querySelectorAll('.team-message').length===90)
    const composer=page.locator('[data-team-workspace]').getByRole('combobox',{name:'Message',exact:true})
    await composer.fill('Keep this private draft')
    await page.locator('.teams-workspace input[type=file]').setInputFiles({name:'draft-note.txt',mimeType:'text/plain',buffer:Buffer.from('Pending upload')})
    await page.locator('.teams-uploaded').getByText('draft-note.txt',{exact:true}).waitFor()
    await verifyTeamClipboard(page, fixture, 'private')
    assert.equal(fixture.records.filter(row=>row.path==='/v1/attachments'&&row.method==='POST').length,0,'selecting a draft attachment does not upload it')
    await page.locator('.teams-messages').evaluate(el=>{el.scrollTop=300})
    await page.waitForTimeout(80)
    await page.evaluate(()=>{window.retainedTeam=document.querySelector('[data-team-workspace]');window.retainedTranscript=document.querySelector('.teams-messages')})
    const rail=page.getByRole('navigation',{name:'Main navigation',exact:true})
    const connections=fixture.records.filter(row=>row.path==='/v1/host/stream').length
    await rail.getByRole('button',{name:'Settings',exact:true}).click()
    await page.getByRole('navigation',{name:'Settings',exact:true}).waitFor()
    assert.equal(await page.locator('[data-team-workspace]').isVisible(),false)
    await rail.getByRole('button',{name:'Teams',exact:true}).click()
    await page.getByRole('heading',{name:'Beta',exact:true}).waitFor()
    assert.equal(await composer.inputValue(),'Keep this private draft')
    assert.equal(await page.getByRole('button',{name:'Members',exact:true}).getAttribute('aria-expanded'),'false')
    // Restoring a hidden workspace is remeasured by ResizeObserver.
    await page.waitForFunction(()=>Math.round(document.querySelector('.teams-sidebar').getBoundingClientRect().width)===280)
    assert.equal(Math.round(await page.locator('.teams-sidebar').evaluate(el=>el.getBoundingClientRect().width)),280)
    await page.locator('.teams-uploaded').getByText('draft-note.txt',{exact:true}).waitFor()
    assert.equal(await page.getByRole('combobox',{name:'Choose team',exact:true}).inputValue(),beta.team.id)
    assert.equal(await page.evaluate(()=>window.retainedTeam===document.querySelector('[data-team-workspace]')&&window.retainedTranscript===document.querySelector('.teams-messages')),true,'navigation retains the actual workspace and transcript nodes')
    assert.ok(Math.abs(await page.locator('.teams-messages').evaluate(el=>el.scrollTop)-300)<2,'return restores the reading position')
    await rail.getByRole('button',{name:'Chats',exact:true}).click()
    await page.locator('[data-team-workspace]').waitFor({state:'hidden'})
    await rail.getByRole('button',{name:'Teams',exact:true}).click()
    assert.equal(await composer.inputValue(),'Keep this private draft')
    // The definition library is part of the retained Team surface too.
    await page.getByRole('button',{name:'Team actions',exact:true}).click()
    await page.getByRole('menuitem',{name:'Definitions',exact:true}).click()
    await page.getByRole('button',{name:'Bot definitions',exact:true}).click()
    await page.getByRole('combobox',{name:'Source',exact:true}).selectOption('builtin')
    await page.getByRole('textbox',{name:'Search definitions',exact:true}).fill('Lin')
    await rail.getByRole('button',{name:'Settings',exact:true}).click()
    await page.getByRole('navigation',{name:'Settings',exact:true}).waitFor()
    await rail.getByRole('button',{name:'Teams',exact:true}).click()
    assert.equal(await page.getByRole('textbox',{name:'Search definitions',exact:true}).inputValue(),'Lin')
    assert.equal(await page.getByRole('combobox',{name:'Source',exact:true}).inputValue(),'builtin')
    await page.getByRole('heading',{name:'Lin',exact:true}).waitFor()
    await page.getByRole('button',{name:'Back to team',exact:true}).click()
    assert.equal(await composer.inputValue(),'Keep this private draft')
    assert.equal(fixture.records.filter(row=>row.path==='/v1/host/stream').length,connections,'returning reuses the single account SSE')
    assert.deepEqual(errors,[])
    await page.screenshot({path:path.join(output,mode+'-retained-team.png')})
    console.log('PASS '+mode+': group/private clipboard images and files, ordinary text paste, retained drafts and navigation; one SSE.')
  } catch(error) { await page?.screenshot({path:path.join(output,mode+'-state-failure.png')}).catch(()=>{});throw error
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
