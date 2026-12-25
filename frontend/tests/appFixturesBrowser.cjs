// Active fixture pages, real SDK bridge and IndexedDB outbox; no Host or model.
// Run from a source export: node frontend/tests/appFixturesBrowser.cjs
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const http = require('node:http')
const { pathToFileURL } = require('node:url')
const { execFileSync } = require('node:child_process')
const { chromium } = require('../../desktop/node_modules/playwright')
async function main() {
  const root = path.resolve(__dirname, '../..')
  const work = await fs.mkdtemp(path.join(os.homedir(), 'kami-app3-browser-'))
  let browser, server
  try {
    const modules = await fs.realpath(root + '/build/apps/node_modules')
    const frontendModules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    const runtime = (await fs.readFile(root + '/internal/apps/runtime.go', 'utf8')).split('const bridgeJS = `')[1].split('`')[0]
    const media = await fs.readFile(root + '/internal/apps/media_runtime.js', 'utf8')
    const resources = work + '/resources'
    await fs.mkdir(resources)
    await fs.copyFile(root + '/frontend/public/icon-192.png', resources + '/cover.png')
    await fs.writeFile(resources + '/notice.txt', 'School trip on Friday')
    execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-y', '-f', 'lavfi', '-i', 'color=c=blue:s=160x120:r=15:d=1', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', resources + '/clip.mp4'])
    const geometry = { asset: { version: '2.0' }, buffers: [{ uri: 'mesh.bin', byteLength: 36 }], bufferViews: [{ buffer: 0, byteLength: 36 }], accessors: [{ bufferView: 0, componentType: 5126, count: 3, type: 'VEC3', min: [-1, 0, 0], max: [0, 1, 0] }], meshes: [{ primitives: [{ attributes: { POSITION: 0 } }] }], nodes: [{ mesh: 0 }], scenes: [{ nodes: [0] }], scene: 0 }
    await fs.writeFile(resources + '/scene.gltf', JSON.stringify(geometry))
    await fs.writeFile(resources + '/mesh.bin', Buffer.from(new Float32Array([-1, 0, 0, 0, 1, 0, 0, 0, 0]).buffer))
    const views = {}
    for (const [id, source] of Object.entries({ checklist: 'checklist.tsx', media: 'media.tsx', application: 'application/src/main.tsx' })) {
      const input = work + '/' + id + '.tsx', fixture = root + '/internal/apps/testdata/' + source
      await fs.writeFile(input, id === 'application' ? `import ${JSON.stringify(fixture)}` : `import React from 'react';import {createRoot} from 'react-dom/client';import App from ${JSON.stringify(fixture)};createRoot(document.getElementById('root')).render(<App/>);`)
      const result = await build({ configFile: false, logLevel: 'error', root: work, define: { 'process.env.NODE_ENV': JSON.stringify('production') },
        plugins: [{ name: 'fixture-resources', resolveId(id) { if (/\.(png|mp4|txt)$/.test(id)) return resources + '/' + path.basename(id) } }],
        resolve: { alias: { '@kami/apps': root + '/build/apps/sdk/index.jsx', 'react-dom': modules + '/react-dom', react: modules + '/react', 'three/addons': modules + '/three/examples/jsm', three: modules + '/three' } },
        build: { write: false, minify: false, lib: { entry: input, formats: ['iife'], name: 'Fixture', cssFileName: 'fixture' } },
      })
      const output = (Array.isArray(result) ? result : [result]).flatMap(bundle => bundle.output)
      const code = output.filter(file => file.type === 'chunk').map(file => file.code).join('\n')
      const css = output.filter(file => file.fileName.endsWith('.css')).map(file => file.source).join('\n')
      views[id] = `<style>${css}</style><div id="root"></div><script>${runtime}\n${media}\n${code.replace(/<\/script/gi, '<\\/script')}</script>`
    }
    await fs.writeFile(work + '/index.html', '<div id="root"></div><script type="module" src="/entry.tsx"></script>')
    const src = root + '/frontend/src'
    await fs.writeFile(work + '/entry.tsx', `import React from 'react';import {createRoot} from 'react-dom/client';
import {AppCache} from '${src}/apps/cache.ts';import {browserAppStorage} from '${src}/apps/browserStorage.ts';import {AppCacheContext} from '${src}/apps/cacheContext.tsx';import {AppFrame} from '${src}/apps/Apps.tsx';import {LocaleProvider} from '${src}/locale.tsx';
const views=${JSON.stringify(views)}, id=new URL(location.href).searchParams.get('app');
const storage=browserAppStorage('fixture-tests');window.storage=storage;
const cache=new AppCache(async path=>{if(path.endsWith('/view'))return {app:{id,title:id,position:0},html:views[id]};throw Error('offline')},storage);window.cache=cache;
createRoot(document.getElementById('root')).render(<LocaleProvider><AppCacheContext.Provider value={cache}><AppFrame id={id} title={id} request={cache.pageRequest(id)} t={text=>text}/></AppCacheContext.Provider></LocaleProvider>);`)
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': frontendModules + '/react-dom', react: frontendModules + '/react' } }, build: { outDir: work + '/dist', minify: false } })
    server = http.createServer(async (req, res) => {
      const name = new URL(req.url, 'http://127.0.0.1').pathname
      const file = name === '/' ? '/index.html' : name
      const resource = /^\/(media|geometry)\//.test(file)
      const data = await fs.readFile(resource ? resources + '/' + path.basename(file) : work + '/dist' + file).catch(() => undefined)
      res.writeHead(data ? 200 : 404, { 'Access-Control-Allow-Origin': '*', 'Content-Type': file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : file.endsWith('.png') ? 'image/png' : file.endsWith('.mp4') ? 'video/mp4' : file.endsWith('.gltf') ? 'model/gltf+json' : file.endsWith('.bin') ? 'application/octet-stream' : 'text/html' }).end(data)
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, args: ['--use-angle=swiftshader', '--enable-unsafe-swiftshader'], ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage(), errors = []
    page.on('pageerror', error => { errors.push(error.message); console.error('page error:', error.message) }); page.setDefaultTimeout(8000)
    const open = async id => { await page.goto('http://127.0.0.1:' + server.address().port + '/?app=' + id); return page.frameLocator('iframe') }
    let frame = await open('checklist')
    await frame.getByLabel('New item').fill('Passport')
    await frame.getByRole('button', { name: 'Add', exact: true }).click()
    await frame.getByLabel('Passport', { exact: true }).click()
    await frame.locator('input[type=checkbox]:checked').waitFor()
    await page.reload()
    assert.equal(await frame.getByLabel('Passport', { exact: true }).isChecked(), true)
    const state = await page.evaluate(() => window.storage.records.read('checklist'))
    assert.equal(state.queue[0].changes[0].collection, 'items')
    assert.deepEqual(state.queue[1].changes[0].value, { done: true }, 'toggle edits only its own field')
    await frame.getByLabel('New item').fill('Unsaved draft')
    await page.evaluate(() => window.cache.records('checklist').mutate([{ changeId: 'external', operation: 'put', collection: 'items', id: 'second', value: { title: 'Tickets', done: false } }]))
    await frame.getByLabel('Tickets', { exact: true }).waitFor()
    assert.equal(await frame.getByLabel('New item').inputValue(), 'Unsaved draft')
    frame = await open('media')
    await frame.getByRole('heading', { name: 'Family gallery' }).waitFor()
    await page.evaluate(() => window.cache.records('media').mutate([{ changeId: 'gallery', operation: 'put', collection: 'gallery', id: 'media', value: { image: { assetId: '11111111-1111-4111-8111-111111111111' } } }]))
    await frame.getByAltText('Uploaded photo').waitFor()
    await page.reload(); await frame.getByAltText('Uploaded photo').waitFor()
    frame = await open('application')
    await frame.getByRole('status').filter({ hasText: 'model ready' }).waitFor()
    await frame.getByText('Saved count: 0', { exact: true }).waitFor()
    await frame.getByRole('button', { name: 'Save count', exact: true }).click()
    await frame.getByText('Saved count: 1', { exact: true }).waitFor()
    await page.reload(); await frame.getByText('Saved count: 1', { exact: true }).waitFor()
    const saved = await page.evaluate(() => window.storage.records.read('application'))
    assert.deepEqual(saved.queue[0].changes[0].value, { count: 1 })
    assert.deepEqual(errors, [])
    console.log('PASS: all three real fixture pages use the records SDK; offline reload, field patches, watch updates and unsaved draft preservation')
  } finally {
    await browser?.close()
    if (server) await new Promise(resolve => server.close(resolve))
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
