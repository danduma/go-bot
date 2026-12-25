const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const { chromium, _electron } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')
async function run() {
 const root = path.resolve(__dirname, '../..'), native = process.env.APPS_NATIVE_DESKTOP === '1'
 const out = path.join(root, 'test-results/app-media', native ? 'desktop' : 'web')
 await fs.mkdir(out, { recursive: true })
 const csp = (await fs.readFile(path.join(root, 'internal/controller/web.go'), 'utf8')).match(/Set\("Content-Security-Policy", "([^"]+)"\)/)[1]
 const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist'), appBackend: process.env.APPS_BACKEND, appCard: process.env.APPS_ID, csp })
 const profile = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-app-media-'))
 let app, browser, page
 const errors = [], checks = []
 try {
  if (native) {
   app = await _electron.launch({ args: [path.join(root, 'desktop')], env: { ...process.env, KAMI_DESKTOP_USER_DATA: profile, KAMI_DESKTOP_CONTROLLER: fixture.origin } })
   page = await app.firstWindow()
  } else {
   browser = await chromium.launch({ channel: 'chrome', headless: true })
   page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' })
   await page.goto(fixture.origin)
  }
  page.on('console',message=>{if(message.type()==='error')console.error('BROWSER',message.text())});
  page.setDefaultTimeout(20000); page.on('pageerror', e => errors.push(e.message))
  await page.locator('.language-picker select').selectOption('en')
  await signIn(page)
  const card = page.locator('.chat-app-card').first()
  await card.waitFor()
  const thumbnail = card.frameLocator('iframe').getByAltText('Cover', { exact: true })
  await thumbnail.waitFor()
  await thumbnail.evaluate(img => img.complete && img.naturalWidth ? undefined : new Promise((resolve, reject) => { img.onload = resolve; img.onerror = reject }))
  assert.equal(fixture.records.filter(r => r.path.endsWith('/content') && r.search.includes('variant=playback')).length, 0)
  await card.screenshot({ path: path.join(out, 'preview.png') })
  checks.push('relative image import displays in chat; preview loads no video bodies')
  await card.click()
  const frame = page.frameLocator('.app-content > .app-view iframe')
  await frame.getByRole('heading', { name: 'Family gallery' }).waitFor()
  await frame.getByAltText('Cover', { exact: true }).evaluate(img => img.complete && img.naturalWidth ? undefined : new Promise((resolve, reject) => { img.onload = resolve; img.onerror = reject }))
  const video = frame.locator('video')
  await video.evaluate(v => v.play())
  await frame.locator('video').evaluate(v => new Promise(resolve => { const done = () => { if (v.currentTime > .1) { v.pause(); v.removeEventListener('timeupdate', done); resolve() } }; done(); v.addEventListener('timeupdate', done) }))
  await video.evaluate(async first => {
    first.loop = true; await first.play()
    const second = document.createElement('video'); second.src = first.src; document.body.append(second)
    await second.play()
    if (!first.paused) throw Error('Concurrent video audio was not paused')
    second.pause(); second.remove(); await first.play()
  })
  await page.evaluate(() => window.dispatchEvent(new Event('blur')))
  await video.evaluate(v => v.paused ? undefined : new Promise(resolve => v.addEventListener('pause', resolve, {once:true})))
  assert.equal(await page.locator('.app-content iframe').getAttribute('allowfullscreen'), '')
  checks.push('published MP4 plays; concurrent playback and shell backgrounding pause prior video')
  const beforeCancel = fixture.records.filter(r => r.method === 'POST' && r.path.endsWith('/assets')).length
  const cancelledPicker = page.waitForEvent('filechooser')
  await frame.getByRole('button', { name: 'Upload photo', exact: true }).click()
  await (await cancelledPicker).setFiles([])
  await page.locator('.app-upload-progress').waitFor({ state: 'detached' })
  assert.equal(fixture.records.filter(r => r.method === 'POST' && r.path.endsWith('/assets')).length, beforeCancel)
  checks.push('cancelling the system picker leaves no upload or record mutation')
  fixture.failNextAppRecords()
  const countUploads = () => fixture.records.filter(r => r.method === 'POST' && r.path.endsWith('/assets')).length
  const before = countUploads()
  const chooser = page.waitForEvent('filechooser')
  await frame.getByRole('button', { name: 'Upload photo', exact: true }).click()
  await (await chooser).setFiles(process.env.APPS_UPLOAD)
  await page.getByRole('alert').filter({ hasText: 'simulated save failure' }).waitFor()
  assert.equal(countUploads(), before + 1)
  await page.getByRole('button', { name: 'Retry', exact: true }).click()
  await frame.getByAltText('Uploaded photo').waitFor()
  assert.equal(countUploads(), before + 1)
  checks.push('user upload stores an asset; failed record sync retries without reuploading')
  const documentChooser = page.waitForEvent('filechooser')
  await frame.getByRole('button', { name: 'Upload document', exact: true }).click()
  await (await documentChooser).setFiles({ name: 'school-notice.txt', mimeType: 'text/plain', buffer: Buffer.from('Uploaded school trip notice for Monday') })
  await frame.getByRole('button', { name: 'school-notice.txt', exact: true }).waitFor()
  const videoChooser = page.waitForEvent('filechooser')
  await frame.getByRole('button', { name: 'Upload video', exact: true }).click()
  await (await videoChooser).setFiles(process.env.APPS_VIDEO)
  await frame.getByLabel('Uploaded video').waitFor()
  if (native) {
    const filename = path.join(profile, 'notice.txt')
    await app.evaluate(({session}, filename) => session.defaultSession.once('will-download', (_event, item) => item.setSavePath(filename)), filename)
    await frame.getByRole('link', { name: 'Download notice', exact: true }).click()
    for (let attempt=0; ;attempt++) {
      try { assert.equal(await fs.readFile(filename, 'utf8'), 'School trip on Friday'); break }
      catch (error) { if(attempt>100)throw error;await page.waitForTimeout(50) }
    }
  } else {
    const downloading = page.waitForEvent('download')
    await frame.getByRole('link', { name: 'Download notice', exact: true }).click()
    const downloaded = await downloading
    assert.equal(downloaded.suggestedFilename(), 'notice.txt')
    await downloaded.delete()
  }
  checks.push('video picker and AppVideo resolve saved references; imported ordinary files download')
  await page.screenshot({ path: path.join(out, 'app.png') })
  await page.waitForFunction(async id => { const r = await fetch('/v1/apps/' + id + '/records/gallery/media'); if (!r.ok) return false; const row = await r.json(); return !!(row.value.image?.assetId && row.value.file?.assetId && row.value.video?.assetId) }, process.env.APPS_ID)
  const saved = await fetch(process.env.APPS_BACKEND + '/v1/apps/' + process.env.APPS_ID + '/records/gallery/media').then(r => r.json())
  assert.ok(saved.value.image.assetId && saved.value.file.assetId && saved.value.video.assetId)
  assert.ok(!JSON.stringify(saved).includes('base64'))
  checks.push('ordinary files and images both persist as IDs in records')
  await page.getByRole('button', { name: 'Chats', exact: true }).click()
  await card.waitFor()
  assert.equal(fixture.records.filter(r => r.path.endsWith('/view')).length, 1)
  assert.deepEqual(errors, [])
  await fs.writeFile(path.join(out, 'result.json'), JSON.stringify({ native, checks, errors, inferenceCalls: 0 }, null, 2))
  console.log(JSON.stringify({ native, checks, errors }))
 } catch (error) {
  if (page) { await page.screenshot({ path: path.join(out, 'error.png'), fullPage: true }); console.error((await page.locator('body').innerText()).slice(-1400)); for (const frame of page.frames().slice(1)) console.error('FRAME',await frame.locator('body').innerText().catch(()=>'')); console.error('REQUESTS',JSON.stringify(fixture.records.filter(r=>r.path.includes('/apps')).map(({method,path,search})=>({method,path,search})))) }
  throw error
 } finally {
  await app?.close(); await browser?.close(); await fixture.close(); await fs.rm(profile, { recursive: true, force: true })
 }
}
run().catch(e => { console.error(e); process.exitCode = 1 })
