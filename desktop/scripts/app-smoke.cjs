const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const {chromium,_electron} = require('playwright')
const {startFixture} = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')
async function run(){
 const root=path.resolve(__dirname,'../..'),native=process.env.APPS_NATIVE_DESKTOP==='1'
 const csp=(await fs.readFile(path.join(root,'internal/controller/web.go'),'utf8')).match(/Set\("Content-Security-Policy", "([^"]+)"\)/)[1]
 const fixture=await startFixture({webRoot:path.join(root,'frontend/dist'),appBackend:process.env.APPS_BACKEND,appCard:process.env.APPS_ID,csp})
 const profile=await fs.mkdtemp(path.join(os.tmpdir(),'app-')),output=path.join(root,'test-results/app',native?'desktop':'web');await fs.mkdir(output,{recursive:true})
 let browser,app,page
 const errors=[],checks=[]
 try{
  if(native){app=await _electron.launch({args:[path.join(root,'desktop')],env:{...process.env,KAMI_DESKTOP_USER_DATA:profile,KAMI_DESKTOP_CONTROLLER:fixture.origin}});page=await app.firstWindow()}
  else{browser=await chromium.launch({channel:'chrome',headless:true,args:['--use-angle=swiftshader','--enable-unsafe-swiftshader']});page=await browser.newPage({viewport:{width:390,height:844}});await page.goto(fixture.origin)}
  page.setDefaultTimeout(20000);page.on('pageerror',e=>errors.push(e.message));page.on('console',m=>{if(m.type()==='error')console.error('browser:',m.text())})
  await page.locator('.language-picker select').selectOption('en');await signIn(page)
  const card=page.locator('.chat-app-card').first();await card.waitFor();await card.click()
  const frame=page.frameLocator('.app-content > .app-view iframe')
  await frame.getByRole('status').filter({hasText:'Three r187 · Dynamic module loaded · model ready'}).waitFor()
  assert.equal(await page.getByRole('button',{name:'Manage app',exact:true}).count(),0)
  await frame.getByAltText('App cover',{exact:true}).evaluate(img=>img.complete&&img.naturalWidth?undefined:new Promise((resolve,reject)=>{img.onload=resolve;img.onerror=reject}))
  assert.ok(await frame.getByLabel('3D scene').evaluate(canvas=>Number(canvas.dataset.frames)>0))
  checks.push('ordinary Vite output loads modules, Three r187, GLTF sidecar, texture, CSS and canvas')
  await frame.getByLabel('App video').evaluate(v=>v.play());await frame.getByLabel('App video').evaluate(v=>new Promise(resolve=>{const check=()=>{if(v.currentTime>.1){v.pause();v.removeEventListener('timeupdate',check);resolve()}};v.addEventListener('timeupdate',check);check()}));checks.push('application-owned video plays from the deployed directory')
  await frame.getByRole('button',{name:'Save count',exact:true}).click();await frame.getByText('Saved count: 1',{exact:true}).waitFor()
  const chooser=page.waitForEvent('filechooser');await frame.getByRole('button',{name:'Upload image',exact:true}).click();await(await chooser).setFiles(process.env.APPS_UPLOAD)
  await frame.getByAltText('User image',{exact:true}).evaluate(img=>img.complete&&img.naturalWidth?undefined:new Promise((resolve,reject)=>{img.onload=resolve;img.onerror=reject}))
  await page.waitForFunction(async id=>{const r=await fetch('/v1/apps/'+id+'/records/settings/main');if(!r.ok)return false;const row=await r.json();return row.value.count===1&&!!row.value.image?.assetId},process.env.APPS_ID)
  const data=await fetch(process.env.APPS_BACKEND+'/v1/apps/'+process.env.APPS_ID+'/records/settings/main').then(r=>r.json());assert.equal(data.value.count,1);assert.ok(data.value.image.assetId)
  checks.push('SDK upload stays separate and record persistence works without an Agent call')
  await page.screenshot({path:path.join(output,'phone-width.png')});await page.setViewportSize({width:1200,height:900});await page.screenshot({path:path.join(output,'wide.png')})
  await page.getByRole('button',{name:'Chats',exact:true}).click();await page.locator('.chat-app-card').first().click();await frame.getByText('Saved count: 1',{exact:true}).waitFor();await frame.getByAltText('User image',{exact:true}).waitFor()
  checks.push('reopening preserves uploaded content and app data; no management or version interface')
  assert.deepEqual(errors,[]);await fs.writeFile(path.join(output,'result.json'),JSON.stringify({native,checks,errors},null,2));console.log(JSON.stringify({native,checks,errors}))
 }catch(error){if(page){await page.screenshot({path:path.join(output,'error.png')});for(const f of page.frames())console.error('FRAME',f.url(),await f.locator('body').innerText().catch(()=>''))}throw error}
 finally{await app?.close();await browser?.close();await fixture.close();await fs.rm(profile,{recursive:true,force:true})}
}
run().catch(e=>{console.error(e);process.exitCode=1})
