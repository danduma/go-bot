// Real opaque iframe, SDK, parent bridge and IndexedDB. Synthetic Host transport;
// no accounts or external requests. Run: node frontend/tests/appRecordsBrowser.cjs
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const http = require('node:http')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
async function main() {
  const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-records-browser-'))
  let server, browser
  try {
    const code = (await fs.readFile(root + '/internal/apps/runtime.go', 'utf8')).split('const bridgeJS = `')[1].split('`')[0]
    const html = '<script>' + code + '</script><button id="save" disabled>Save</button><output id="value"></output><script>const meals=kami.records.collection("meals");meals.watch({},rows=>document.getElementById("value").textContent=rows[0]?.value?.name||"empty");document.getElementById("save").onclick=()=>meals.put({name:"Ramen"},"one").then(()=>document.getElementById("save").textContent="Saved");document.getElementById("save").disabled=false;</script>'
    await fs.writeFile(work + '/index.html', '<html><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react';import {createRoot} from 'react-dom/client';
import {AppCache} from '${src}/apps/cache.ts';import {browserAppStorage} from '${src}/apps/browserStorage.ts';import {AppCacheContext} from '${src}/apps/cacheContext.tsx';import {AppFrame} from '${src}/apps/Apps.tsx';import {LocaleProvider} from '${src}/locale.tsx';
window.mode='offline';const storage=browserAppStorage('synthetic');window.storage=storage;window.other=browserAppStorage('other');
const network=async(path,options)=>{if(options?.method==='DELETE')return {};if(path.endsWith('/view'))return {app:{id:'app',title:'Meals',updatedAt:'now',position:0},html:${JSON.stringify(html)}};if(window.mode==='offline')throw Error('offline');if(options?.method==='POST')throw Object.assign(Error('app_record_too_large'),{status:413,details:{error:'app_record_too_large'}});return {changes:[],position:0,more:false}};
const cache=new AppCache(network,storage);window.cache=cache;
createRoot(document.getElementById('root')).render(<LocaleProvider><AppCacheContext.Provider value={cache}><AppFrame id="app" title="Meals" request={cache.pageRequest('app')} t={text=>text}/></AppCacheContext.Provider></LocaleProvider>);`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': modules + '/react-dom', react: modules + '/react' } }, build: { outDir: work + '/dist', minify: false } })
    server = http.createServer(async (request, response) => {
      const name = new URL(request.url, 'http://127.0.0.1').pathname
      const file = name === '/' ? '/index.html' : name
      const data = await fs.readFile(work + '/dist' + file).catch(() => undefined)
      response.writeHead(data ? 200 : 404, { 'Content-Type': file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ locale: 'en-US' }), errors = []
    page.setDefaultTimeout(8000); page.on('pageerror', error => errors.push(String(error)))
    await page.goto('http://127.0.0.1:' + server.address().port)
    const frame = page.frameLocator('iframe')
    await frame.getByRole('button', { name: 'Save', exact: true }).click()
    await frame.getByRole('button', { name: 'Saved', exact: true }).waitFor()
    assert.equal(await frame.locator('#value').textContent(), 'Ramen')
    const saved = await page.evaluate(() => window.storage.records.read('app'))
    assert.equal(saved.queue.length, 1)
    await page.reload()
    await frame.getByText('Ramen', { exact: true }).waitFor()
    assert.deepEqual((await page.evaluate(() => window.storage.records.read('app'))).queue, saved.queue)
    assert.equal(await page.evaluate(() => window.other.records.read('app')), undefined)
    assert.equal(await page.evaluate(() => window.storage.records.read('another-app')), undefined)
    await page.evaluate(async () => { window.mode = 'refuse'; await window.cache.records('app').sync().catch(() => {}) })
    await page.getByRole('alert').filter({ hasText: 'app_record_too_large' }).waitFor()
    assert.equal((await page.evaluate(() => window.storage.records.read('app'))).queue.length, 1)
    await page.getByRole('button', { name: 'Discard refused changes', exact: true }).click()
    await frame.getByText('empty', { exact: true }).waitFor()
    assert.equal((await page.evaluate(() => window.storage.records.read('app'))).queue.length, 0)
    await page.getByRole('alert').waitFor({ state: 'detached' })
    await page.evaluate(() => window.cache.deleteApp('app'))
    assert.equal(await page.evaluate(() => window.storage.records.read('app')), undefined)
    await page.locator('iframe').waitFor({ state: 'detached' })
    assert.deepEqual(errors, [])
    console.log('PASS: opaque iframe SDK → durable IndexedDB → reload; account/app isolation; visible refused write; deletion cleanup')
  } finally {
    await browser?.close()
    if (server) await new Promise(resolve => server.close(resolve))
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
