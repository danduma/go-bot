// The real Connect phone page with synthetic codes. Chrome reads the QR code from a screenshot.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'

async function main() {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-pairing-'))
  let browser, server, issued = 0, lifetime = 300_000, fail = false
  const errors = [], outside = []
  try {
    await fs.writeFile(work + '/index.html', '<html><head><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react'; import {createRoot} from 'react-dom/client';
import {LocaleProvider} from '${src}/locale.tsx'; import {PhonePairing} from '${src}/settings/PhonePairing.tsx'; import '${src}/styles/app.css'
createRoot(document.getElementById('root')).render(<LocaleProvider><main className="model-settings-panel"><PhonePairing userId="synthetic-owner"/></main></LocaleProvider>)`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': modules + '/react-dom', react: modules + '/react' } }, build: { outDir: work + '/dist', minify: false } })
    server = http.createServer(async (req, res) => {
      try {
        const at = new URL(req.url, 'http://localhost').pathname
        if (at === '/v1/pairings') {
          let raw = ''; for await (const chunk of req) raw += chunk
          assert.equal(req.method, 'POST'); assert.equal(raw, '{}'); assert.equal(req.headers['x-user-id'], 'synthetic-owner')
          if (fail) { res.writeHead(503, { 'Content-Type': 'application/json' }).end('{"error":"account store unavailable"}'); return }
          res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ code: 'SYNTHETICCODE000000000000' + ++issued, expiresAt: new Date(Date.now() + lifetime).toISOString() })); return
        }
        const file = at === '/' ? '/index.html' : at
        res.writeHead(200, { 'Content-Type': { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css' }[path.extname(file)] ?? 'application/octet-stream' }).end(await fs.readFile(work + '/dist' + file))
      } catch (error) { errors.push(String(error)); res.writeHead(500).end('{}') }
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    const port = server.address().port
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ locale: 'en-US', viewport: { width: 1100, height: 1000 } })
    page.setDefaultTimeout(8000); page.on('pageerror', error => errors.push(String(error)))
    page.on('request', request => { if (/^https?:/.test(request.url()) && new URL(request.url()).host !== `127.0.0.1:${port}`) outside.push(request.url()) })
    await page.goto(`http://127.0.0.1:${port}/`)

    const field = page.getByLabel('Server address', { exact: true }), text = page.getByLabel('Code as text', { exact: true })
    const qr = page.getByRole('img', { name: 'Code to scan with your phone' })
    const scan = async () => {
      const image = (await qr.screenshot()).toString('base64')
      return page.evaluate(async data => {
        const picture = await createImageBitmap(await (await fetch('data:image/png;base64,' + data)).blob())
        return (await new BarcodeDetector({ formats: ['qr_code'] }).detect(picture)).map(found => found.rawValue)
      }, image)
    }
    const read = value => { assert.match(value, /^kami-pair:v1:[\w-]+$/); return JSON.parse(Buffer.from(value.slice(13), 'base64url').toString()) }

    // On this computer's own address, the phone needs another one.
    await page.getByText('only works on this computer').waitFor()
    assert.equal(await field.inputValue(), '')
    assert.equal(await page.getByRole('button', { name: 'Create code', exact: true }).isDisabled(), true)
    await field.fill('192.168.1.20')
    await page.getByText(`Your phone will connect to http://192.168.1.20:${port}.`, { exact: true }).waitFor()
    assert.equal(issued, 0)
    await page.getByRole('button', { name: 'Create code', exact: true }).click()
    await qr.waitFor()
    const first = await text.inputValue()
    assert.deepEqual(read(first), { server: `http://192.168.1.20:${port}`, code: 'SYNTHETICCODE0000000000001' })
    assert.deepEqual(await scan(), [first])
    if (process.env.PAIRING_SCREENSHOT) await page.screenshot({ path: process.env.PAIRING_SCREENSHOT, fullPage: true })

    // Another address keeps the code, a new code replaces it.
    await field.fill('laptop.example.ts.net')
    assert.deepEqual(read(await text.inputValue()), { server: 'https://laptop.example.ts.net', code: 'SYNTHETICCODE0000000000001' })
    lifetime = 2500
    const before = await text.inputValue()
    await page.getByRole('button', { name: 'Create new code', exact: true }).click()
    await page.waitForFunction(old => { const box = document.querySelector('.phone-code textarea'); return box && box.value !== old }, before)
    assert.equal(read(await text.inputValue()).code, 'SYNTHETICCODE0000000000002')
    await page.getByText('This code has expired. Create a new one.', { exact: true }).waitFor()
    assert.equal(await qr.count(), 0)
    assert.equal(await text.count(), 0)
    fail = true
    await page.getByRole('button', { name: 'Create new code', exact: true }).click()
    await page.getByText('Could not create a code. Try again.', { exact: true }).waitFor()

    assert.doesNotMatch(page.url() + await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage })), /SYNTHETICCODE/)
    assert.deepEqual(outside, [])
    assert.deepEqual(errors, [])
    console.log('Pairing journey: address, scanned QR code, new code, expiry and failure passed')
  } finally {
    await browser?.close()
    if (server) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) }
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
