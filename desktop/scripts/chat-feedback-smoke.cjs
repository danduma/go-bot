const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const {chromium,_electron} = require('playwright')
const {startFixture} = require('./controller-fixture.cjs')

async function run() {
  const root=path.resolve(__dirname,'../..'), native=process.env.TEAM_NATIVE_DESKTOP==='1'
  const profile=await fs.mkdtemp(path.join(os.tmpdir(),'chat-feedback-'))
  const fixture=await startFixture({webRoot:path.join(root,'frontend/dist')})
  // Persisted failures remain execution facts, without becoming chat messages.
  fixture.durable('turn/start',{turn:2})
  fixture.durable('turn/end',{turn:2,reason:{kind:'error',error:{code:'AI_UNKNOWN'}}})
  let app,browser,page
  const errors=[]
  try {
    if(native) {
      app=await _electron.launch({args:[path.join(root,'desktop')],env:{...process.env,GOBOT_DESKTOP_USER_DATA:profile,GOBOT_DESKTOP_CONTROLLER:fixture.origin}})
      page=await app.firstWindow()
      await page.evaluate(()=>localStorage.setItem('go-bot.desktop-language','en'));await page.reload()
    } else {
      browser=await chromium.launch({executablePath:process.env.CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true})
      page=await browser.newPage({viewport:{width:1300,height:900},locale:'en-US'});await page.goto(fixture.origin)
    }
    page.setDefaultTimeout(12000);page.on('pageerror',error=>errors.push(error.message))
    await page.emulateMedia({reducedMotion:'reduce'})
    async function login(){await page.getByLabel('Account name',{exact:true}).fill('desktop-fixture');await page.getByRole('button',{name:'Open account',exact:true}).click();await page.getByText('desktop-plan.txt',{exact:true}).waitFor()}
    await login()
    // Unsent text and files wait in their chat.
    const box=page.getByLabel('Message',{exact:true})
    await box.fill('An unfinished thought')
    await page.locator('.composer input[type=file]').setInputFiles({name:'notes.txt',mimeType:'text/plain',buffer:Buffer.from('notes')})
    await page.locator('.navigation-rail').getByRole('button',{name:'Chats',exact:true}).click()
    await page.locator('.chat-link').filter({hasText:'Project notes'}).click()
    await page.waitForFunction(()=>document.querySelector('#message')?.value==='')
    await page.locator('.chat-link').filter({hasText:'Go Bot'}).click()
    await page.waitForFunction(()=>document.querySelector('#message')?.value==='An unfinished thought')
    await page.locator('.draft-files').getByText('notes.txt',{exact:true}).waitFor()
    await box.fill('');await page.getByRole('button',{name:'Remove notes.txt',exact:true}).click()
    // A message on its way stays unsendable when its chat is reopened, and leaves the box once it arrives.
    const chat=name=>page.locator('.chat-link').filter({hasText:name}), send=page.getByRole('button',{name:'Send message',exact:true})
    const leaveAndReturn=async()=>{await chat('Project notes').click();await page.waitForFunction(()=>document.querySelector('#message')?.value==='');await chat('Go Bot').click();await page.waitForFunction(()=>document.querySelector('#message')?.value==='Only once')}
    let posts=0,answer
    fixture.beforeMessage=()=>{posts++;return new Promise(resolve=>{answer=resolve})}
    await box.fill('Only once')
    await page.locator('.composer input[type=file]').setInputFiles({name:'once.txt',mimeType:'text/plain',buffer:Buffer.from('once')})
    await send.click();await leaveAndReturn()
    assert.equal(await send.isDisabled(),true,'a reopened chat waits for its message')
    await box.press('Enter');assert.equal(posts,1)
    answer(false)
    await page.getByRole('alert').filter({hasText:'Delivery could not be confirmed.'}).waitFor()
    assert.equal(await box.inputValue(),'Only once','a failed message can be sent again')
    await send.click();await leaveAndReturn()
    answer()
    await page.waitForFunction(()=>document.querySelector('#message')?.value==='')
    await page.locator('.draft-files').waitFor({state:'detached'})
    assert.equal(posts,2)
    fixture.beforeMessage=undefined
    const failure='The agent could not finish its reply.'
    assert.equal(await page.getByText(failure,{exact:true}).count(),0,'history does not render an old error')
    const liveFailure=turn=>{fixture.durable('turn/start',{turn});fixture.durable('turn/end',{turn,reason:{kind:'error',error:{code:'AI_UNKNOWN'}}})}
    liveFailure(3)
    await page.getByRole('alert').filter({hasText:failure}).waitFor()
    assert.equal(await page.locator('.transcript').getByText(failure,{exact:true}).count(),0,'error is outside the transcript')
    await page.waitForTimeout(1800)
    liveFailure(4)
    await page.waitForTimeout(1500)
    assert.equal(await page.getByText(failure,{exact:true}).isVisible(),true,'a repeated failure receives its own timeout')
    await page.getByText(failure,{exact:true}).waitFor({state:'hidden',timeout:3500})
    // A failed local action is also transient, even if the turn remains active.
    fixture.durable('turn/start',{turn:5})
    await page.getByRole('button',{name:'Stop generating',exact:true}).click()
    await page.getByText('Generation could not be stopped.',{exact:true}).waitFor()
    await page.getByText('Generation could not be stopped.',{exact:true}).waitFor({state:'hidden',timeout:4500})
    fixture.durable('turn/end',{turn:5,reason:{kind:'completed'}})
    fixture.disconnect()
    await page.waitForTimeout(800)
    assert.equal(await page.getByText(failure,{exact:true}).count(),0,'reconnect does not replay notifications')
    await page.reload()
    assert.equal(await page.getByText(failure,{exact:true}).count(),0,'reopen does not restore notifications from saved errors')
    assert.deepEqual(errors,[])
    console.log('PASS '+(native?'desktop':'web')+': live failures and local action errors expire after 3 seconds; repeated errors reset the timer; history/reconnect/reopen stay silent.')
  } finally {
    if(app){await app.evaluate(({app})=>app.exit(0)).catch(()=>{});await app.close().catch(()=>{})}
    if(browser)await browser.close()
    await fixture.close()
    await fs.rm(profile,{recursive:true,force:true})
  }
}
run().catch(error=>{console.error(error);process.exitCode=1})
