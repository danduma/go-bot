// Real Connect card, synthetic Host responses. All external requests blocked.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-connect-setup-'))
  let browser, server, started = false, step = 'project', failed = false, done = false
  const attempt = { id: 'attempt-1', key: 'connector/google', method: 'browser', status: 'running', prompts: [], notices: [], createdAt: 1, updatedAt: 1 }
  const checks = [], errors = []
  const fields = {
    project: [{ id: 'desktopJSON', label: 'Downloaded Desktop client JSON', secret: true, optional: true }, { id: 'projectId', label: 'Google Cloud project ID' }, { id: 'cloudAccessToken', label: 'Temporary Cloud access token', secret: true }],
    personal: [{ id: 'confirmation', label: 'I configured Personal mode for this project with its creator account' }],
    credentials: [{ id: 'desktopJSON', label: 'Downloaded Desktop client JSON', secret: true }],
  }
  try {
    await fs.writeFile(work + '/index.html', '<html><head><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react'; import {createRoot} from 'react-dom/client';
import {LocaleProvider} from '${src}/locale.tsx'; import {CardContext} from '${src}/chat/cards/useCards.ts';
import {webCardCalls} from '${src}/chat/cards/webCalls.ts'; import {TranscriptCache} from '${src}/chat/transcriptCache.ts';
import {ConnectCard} from '${src}/connections/ConnectCard.tsx';
const calls = webCardCalls('synthetic-owner', new TranscriptCache(), 'saved-chat');
createRoot(document.getElementById('root')).render(<LocaleProvider><CardContext.Provider value={{calls, active:true, busy:false, replies:new Map(), send:async()=>{throw Error('No extra chat message')}, openConnections:()=>{throw Error('No Settings detour')}}}><ConnectCard callId="saved-call" card={{component:'Connect', text:'Connect Google', service:'google'}}/></CardContext.Provider></LocaleProvider>);`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': modules + '/react-dom', react: modules + '/react' } }, build: { outDir: work + '/dist', minify: false } })
    server = http.createServer(async (req, res) => {
      try {
        const at = new URL(req.url, 'http://localhost').pathname
        if (!at.startsWith('/v1/')) {
          const file = at === '/' ? '/index.html' : at
          const data = await fs.readFile(work + '/dist' + file)
          res.writeHead(200, { 'Content-Type': { '.html': 'text/html', '.js': 'text/javascript' }[path.extname(file)] ?? 'text/plain' }).end(data); return
        }
        assert.equal(req.headers['x-user-id'], 'synthetic-owner')
        let raw = ''; for await (const chunk of req) raw += chunk
        const body = raw ? JSON.parse(raw) : undefined
        let value
        if (at === '/v1/connectors/chat/saved-chat/saved-call/check') {
          assert.equal(req.method, 'POST'); assert.equal(body.step, step); checks.push(body)
          if (step === 'project' && !failed) { failed = true; res.writeHead(400, { 'Content-Type': 'application/json' }).end('{"error":"invalid_connection_request","message":"Enable synthetic API"}'); return }
          if (step === 'personal') assert.deepEqual(body.values, { confirmation: 'true' })
          if (step === 'credentials') done = true
          else step = step === 'project' ? 'personal' : 'credentials'
        } else if (at === '/v1/connectors/chat/saved-chat/saved-call') {
          if (req.method === 'POST') { assert.deepEqual(body, { permissions: ['mail'] }); started = true }
        } else if (at === '/v1/host/extensions/authorization') value = req.method === 'GET' ? [] : attempt
        else if (at === '/v1/host/extensions/authorization/attempt-1') value = attempt
        else if (at === '/v1/host/mcp') value = { status: { servers: [] } }
        else throw Error('Unexpected endpoint: ' + at)
        value ??= done ? { service: 'google', status: 'signin', connectionId: 'google', method: 'app' }
          : { service: 'google', status: 'setup', ...(started && { step, fields: fields[step], redirect: 'http://localhost:47215/callback', ...(step === 'project' && failed && { error: 'Enable synthetic API' }) }) }
        res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
      } catch (error) { errors.push(String(error)); res.writeHead(500).end('{}') }
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ locale: 'en-US' })
    page.setDefaultTimeout(8000); page.on('pageerror', error => errors.push(String(error)))
    await page.route('https://**/*', route => route.abort())
    await page.goto(`http://127.0.0.1:${server.address().port}/`)
    const card = page.getByRole('region', { name: 'Connect Gmail' })
    await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
    const check = card.getByRole('button', { name: 'Check this step', exact: true }), choose = card.getByRole('button', { name: 'Choose JSON file', exact: true })
    // Someone who has the file sees the file button alone.
    await choose.waitFor()
    assert.equal(await card.getByRole('textbox').count(), 0)
    assert.equal(await check.count(), 0)
    if (process.env.SHOTS) await page.screenshot({ path: process.env.SHOTS + '/web-have.png' })
    await card.getByRole('tab', { name: 'Create new', exact: true }).click()
    assert.equal(await choose.count(), 0)
    if (process.env.SHOTS) await page.screenshot({ path: process.env.SHOTS + '/web-create.png' })
    assert.equal(await check.isDisabled(), true)
    await card.getByLabel('Google Cloud project ID', { exact: true }).fill('synthetic-project')
    await card.getByLabel('Temporary Cloud access token', { exact: true }).fill('synthetic-token')
    await check.click()
    await card.getByText('Enable synthetic API', { exact: true }).waitFor()
    assert.equal(await card.getByLabel('Google Cloud project ID', { exact: true }).inputValue(), 'synthetic-project')
    await check.click()
    await card.getByRole('checkbox').waitFor()
    assert.equal(await check.isDisabled(), true)
    await page.reload()
    await card.getByRole('checkbox').waitFor()
    assert.equal(await card.getByRole('checkbox').isChecked(), false)
    assert.equal(await card.getByLabel('Temporary Cloud access token').count(), 0)
    await card.getByRole('checkbox').check()
    await check.click()
    await choose.waitFor()
    const file = text => card.locator('input[type=file]').setInputFiles({ name: 'client_secret.json', mimeType: 'application/json', buffer: Buffer.from(text) })
    await file('not JSON')
    await card.getByText('Select a valid JSON configuration file.', { exact: true }).waitFor()
    assert.equal(checks.length, 3)
    await file('{"installed":{"project_id":"synthetic-project"}}')
    // The last step goes straight on to the sign-in.
    await page.getByRole('dialog').waitFor()
    await card.getByText('Finish signing in with Google to go on.', { exact: true }).waitFor()
    assert.equal(checks.length, 4)
    assert.deepEqual(Object.keys(checks[3].values), ['desktopJSON'])
    assert.equal(await choose.count(), 0)
    assert.deepEqual(errors, [])
    console.log('Connect setup journey: failed check, retry, confirmation, reload, Desktop JSON and sign-in passed')
  } finally {
    await browser?.close()
    if (server) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) }
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
