// Real Connect card and Settings on one synthetic Host whose permissions change underneath them.
// KAMI_SHOTS=<directory> keeps pictures of every state.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src', shots = process.env.KAMI_SHOTS

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-connect-permissions-'))
  let browser, server
  const errors = [], names = { mail: 'Gmail', calendar: 'Calendar', files: 'Drive' }
  let host
  const reset = more => { host = { chosen: ['mail'], allowed: [], status: 'setup', changes: false, down: false, refuse: false, patches: [], starts: [], ...more } }
  const permissions = () => Object.entries(names).map(([id, name]) => ({ id, name, chosen: host.chosen.includes(id), allowed: host.allowed.includes(id), changes: false, ...(host.chosen.includes(id) && !host.allowed.includes(id) && { missing: true }) }))
  const attempt = { id: 'attempt-1', key: 'connector/google', label: 'Google', method: 'browser', status: 'running', prompts: [], notices: [], createdAt: 1, updatedAt: 1 }
  const flow = () => ({ service: 'google', status: host.status, permissions: host.unreadable ? [null] : permissions(), access: 'ask', changes: host.changes, ...(host.status !== 'setup' && { connectionId: 'google', method: 'app' }), ...(host.status === 'completed' && { account: 'owner@example.com' }) })
  try {
    await fs.writeFile(work + '/index.html', '<html><head><meta name="viewport" content="width=device-width"><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react'; import {createRoot} from 'react-dom/client'; import '${src}/styles/app.css';
import {LocaleProvider} from '${src}/locale.tsx'; import {CardContext} from '${src}/chat/cards/useCards.ts';
import {webCardCalls} from '${src}/chat/cards/webCalls.ts'; import {TranscriptCache} from '${src}/chat/transcriptCache.ts';
import {CardView} from '${src}/chat/cards/CardView.tsx'; import {Connections} from '${src}/settings/Connections.tsx';
const cache = new TranscriptCache(), calls = webCardCalls('synthetic-owner', cache, 'saved-chat');
if (location.search.includes('dark')) document.documentElement.dataset.theme = 'dark';
createRoot(document.getElementById('root')).render(<LocaleProvider><main style={{padding:16,maxWidth:720}}>{location.search.includes('settings') ? <Connections userId="synthetic-owner" cache={cache}/>
  : <CardContext.Provider value={{calls, active:true, busy:false, replies:new Map(), send:async()=>{throw Error('No chat message')}, openConnections:()=>{throw Error('No Settings detour')}}}><CardView callId="saved-call" userId="synthetic-owner" card={{component:'Connect', text:'Connect Gmail', service:'google', permissions:['mail']}}/>{location.search.includes('whole') && <p>The rest of the chat</p>}</CardContext.Provider>}</main></LocaleProvider>);`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await build({ configFile: false, logLevel: 'error', root: work, publicDir: false, resolve: { alias: [{ find: /^react-dom(?=\/|$)/, replacement: modules + '/react-dom' }, { find: /^react(?=\/|$)/, replacement: modules + '/react' }] }, build: { outDir: work + '/dist', minify: false } })
    server = http.createServer(async (req, res) => {
      const json = (status, value) => res.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
      try {
        const at = new URL(req.url, 'http://localhost').pathname
        if (!at.startsWith('/v1/')) {
          const file = at === '/' ? '/index.html' : at
          const data = await fs.readFile(work + '/dist' + file)
          res.writeHead(200, { 'Content-Type': { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css' }[path.extname(file)] ?? 'application/octet-stream' }).end(data); return
        }
        let raw = ''; for await (const chunk of req) raw += chunk
        const body = raw ? JSON.parse(raw) : undefined
        if (host.down) return json(503, { error: 'host_unavailable' })
        if (at === '/v1/connectors/chat/saved-chat/saved-call') {
          if (req.method === 'POST') {
            host.starts.push(body.permissions)
            if (host.refuse) return json(409, { error: 'refused' })
            host.chosen = [...new Set([...host.allowed, ...body.permissions])]; host.status = 'signin'
          }
          return json(200, flow())
        }
        if (at === '/v1/host/extensions/authorization') return json(200, req.method === 'GET' || host.broken ? [] : attempt)
        if (at === '/v1/host/extensions/authorization/attempt-1') return json(200, attempt)
        if (at === '/v1/host/mcp') return json(200, { status: { servers: [] } })
        if (at === '/v1/connectors/google' && req.method === 'PATCH') {
          host.patches.push(body)
          if (host.refuse) return json(500, { error: 'internal' })
          host.chosen = body.parts; host.allowed = host.allowed.filter(id => body.parts.includes(id))
        }
        const connection = { id: 'google', service: 'google', method: 'app', name: 'Google', account: 'owner@example.com', access: 'ask', index: ['mail'], shell: false, status: 'connected', permissions: permissions(), indexed: [] }
        if (at === '/v1/connectors/google') return json(200, connection)
        if (at === '/v1/connectors') return json(200, { redirect: 'http://localhost:47215/callback', connections: [connection], services: [{ id: 'google', name: 'Google', category: 'Mail', about: '', methods: ['app'], fields: [], permissions: permissions(), sources: Object.entries(names).map(([id, name]) => ({ id, name })) }] })
        throw Error('Unexpected request: ' + req.method + ' ' + at)
      } catch (error) { errors.push(String(error)); json(500, {}) }
    })
    reset(); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const origin = `http://127.0.0.1:${server.address().port}/`
    for (const theme of ['', 'dark']) {
      const page = await browser.newPage({ locale: 'en-US', viewport: { width: 400, height: 700 } })
      page.setDefaultTimeout(8000); page.on('pageerror', error => { if (!host.unreadable) errors.push(String(error)) })
      await page.route('https://**/*', route => route.abort())
      const shot = async name => { if (shots) await page.screenshot({ path: `${shots}/${name}${theme && '-dark'}.png` }) }
      const box = name => page.getByRole('checkbox', { name: new RegExp('^' + name) })
      const go = page.getByRole('button', { name: 'Continue with Google', exact: true })

      reset(); await page.goto(origin + '?' + theme)
      await page.getByRole('region', { name: 'Connect Gmail' }).waitFor(); await box('Gmail').waitFor()
      assert.deepEqual([await box('Gmail').isChecked(), await box('Calendar').isChecked(), await box('Drive').isChecked()], [true, false, false])
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'the card fits a phone')
      await shot('1-ask')
      await page.getByRole('button', { name: 'Find out more' }).click()
      await page.getByRole('dialog', { name: 'What Kami can do with your Google account' }).waitFor(); await shot('2-more')
      await page.getByRole('button', { name: 'Close', exact: true }).click()

      // Nothing ticked cannot be sent. A refused start and a stopped Host both recover with one tap.
      await box('Gmail').uncheck(); assert.equal(await go.isDisabled(), true); await box('Gmail').check()
      await box('Drive').check(); host.refuse = true; await go.click()
      await page.getByText('Could not continue the sign-in. Try again.').waitFor()
      assert.equal(await box('Drive').isChecked(), true, 'ticks survive a failure'); await shot('3-failed')
      host.refuse = false; host.broken = true; await page.getByRole('button', { name: 'Try again', exact: true }).click()
      await page.waitForTimeout(300); await page.getByText('Could not continue the sign-in. Try again.').waitFor()
      host.broken = false; await page.getByRole('button', { name: 'Try again', exact: true }).click()
      await page.getByRole('dialog').waitFor(); await page.getByRole('button', { name: 'Close', exact: true }).click()
      assert.deepEqual(host.starts, [['mail', 'files'], ['mail', 'files'], ['mail', 'files']])
      await page.getByText('Finish signing in with Google to go on.').waitFor(); await shot('4-waiting')
      host.down = true; await page.reload(); await page.getByText('Could not reach Kami.').waitFor()
      host.down = false; await page.getByRole('button', { name: 'Try again', exact: true }).click(); await go.waitFor()
      assert.equal(await page.getByRole('alert').count(), 0)

      // Google allowed only a part of it.
      host.status = 'completed'; host.allowed = ['mail']; await page.reload()
      await page.getByRole('region', { name: 'Gmail', exact: true }).waitFor(); await page.getByText('Drive was not allowed.').waitFor(); await shot('5-connected')

      // Settings adds, removes and keeps the last one. A failed change shows what is true.
      host.chosen = ['mail', 'calendar']; host.allowed = ['mail', 'calendar']; await page.goto(origin + '?settings' + theme)
      await page.getByRole('button', { name: /owner@example.com|Google/ }).first().click()
      const group = page.getByRole('group', { name: 'What Kami may use' }), part = name => group.getByRole('checkbox', { name: new RegExp('^' + name) })
      await part('Calendar').click(); await group.getByRole('checkbox', { checked: true }).nth(1).waitFor({ state: 'detached' })
      assert.deepEqual(host.patches.at(-1), { parts: ['mail'] })
      assert.equal(await part('Gmail').isDisabled(), true, 'the last permission goes with the connection')
      await part('Drive').click(); await group.getByRole('button', { name: 'Allow: Drive' }).waitFor(); await group.scrollIntoViewIfNeeded(); await shot('6-settings')
      assert.deepEqual(host.patches.at(-1), { parts: ['mail', 'files'] })
      host.refuse = true; await part('Drive').click(); await page.getByRole('alert').first().waitFor()
      assert.equal(await part('Drive').isChecked(), true)
      // The finished card in the chat still opens after its permission was removed.
      host.refuse = false; host.chosen = ['files']; host.allowed = []; await page.goto(origin + '?' + theme)
      await page.getByRole('region').first().waitFor(); await shot('7-removed')
      // Permissions that cannot be drawn leave the text of the card and the rest of the page.
      host.unreadable = true; await page.goto(origin + '?whole' + theme)
      await page.locator('.chat-card-text', { hasText: 'Connect Gmail' }).waitFor()
      await page.getByText('The rest of the chat').waitFor()
      await page.close()
    }
    assert.deepEqual(errors, [])
    console.log('Connect permissions journey passed: ticks, explanation, refusal, stopped Host, partial consent, adding and removing in Settings, both themes.')
  } finally {
    await browser?.close()
    if (server) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) }
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
