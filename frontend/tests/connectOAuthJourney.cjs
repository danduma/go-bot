// Real Connect card and authorization panels; synthetic HTTP provider boundary.
// No browser navigation to providers, accounts, models or external side effects.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-connect-oauth-'))
  let browser, server, starts = 0, answers = 0, completed = false, mcpMode = false, started = false
  let mcpAttempt
  const writes = [], errors = []
  const redirect = 'http://localhost:47215/callback'
  const attempt = { id: 'attempt-1', key: 'connector/google', label: 'Google', method: 'browser', status: 'running', notices: [], prompts: [
    { id: 'callback-1', kind: 'text', message: 'Sign in with your browser, then enter the complete address it ends on.', loopback: {
      authorizationUrl: 'https://accounts.example/authorize?redirect_uri=' + encodeURIComponent(redirect) + '&state=synthetic-state', redirectUri: redirect, state: 'synthetic-state',
    } },
  ] }
  try {
    await fs.writeFile(work + '/index.html', '<html><head><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react'; import {createRoot} from 'react-dom/client';
import {LocaleProvider} from '${src}/locale.tsx'; import {CardContext} from '${src}/chat/cards/useCards.ts';
import {webCardCalls} from '${src}/chat/cards/webCalls.ts'; import {TranscriptCache} from '${src}/chat/transcriptCache.ts';
import {ConnectCard} from '${src}/connections/ConnectCard.tsx'; import {setPlatform} from '${src}/platform.ts';
const cache = new TranscriptCache(), calls = webCardCalls('synthetic-owner', cache, 'saved-chat');
if (location.search.includes('native')) setPlatform({oauth: {open: async () => '${redirect}?code=synthetic-code&state=synthetic-state', cancel: async () => {}}});
createRoot(document.getElementById('root')).render(<LocaleProvider><CardContext.Provider value={{calls, active:true, busy:false, replies:new Map(), send:async()=>{throw Error('No chat message may resume work')}, openConnections:()=>{throw Error('No Settings detour')}}}><ConnectCard callId="saved-call" card={{component:'Connect', text:'Connect Google', service:'google'}}/></CardContext.Provider></LocaleProvider>);`)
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
        if (req.method !== 'GET') writes.push({ at, body })
        let value
        if (at === '/v1/connectors/chat/saved-chat/saved-call') {
          if (req.method === 'POST') {
            assert.deepEqual(body, { permissions: ['mail'] })
            if (!started) {
              starts++
              if (mcpMode) mcpAttempt = { id: 'mcp-attempt', phase: 'waiting-browser', url: 'https://accounts.example/mcp' }
            }
            started = true
          }
          value = started ? { service: 'google', connectionId: mcpMode ? 'notion' : 'google', method: mcpMode ? 'signin' : 'app', status: completed ? 'completed' : 'signin', url: mcpMode ? 'https://accounts.example/mcp' : attempt.prompts[0]?.loopback.authorizationUrl } : { service: 'google', status: 'setup' }
        }
        else if (at === '/v1/host/mcp') value = { status: { servers: mcpMode ? [{ name: 'notion', source: 'connectors', state: completed ? 'connected' : 'waiting-authorization', oauthEnabled: true, authorization: mcpAttempt }] : [] } }
        else if (at === '/v1/host/mcp/servers/notion/authorize') {
          starts++; mcpAttempt = { id: 'mcp-attempt', phase: 'waiting-browser', url: 'https://accounts.example/mcp' }; value = mcpAttempt
        }
        else if (at === '/v1/host/extensions/authorization' && req.method === 'GET') value = [{ key: attempt.key, label: 'Google', methods: [{ id: 'browser', label: 'Sign in' }], configured: completed, inFlight: starts > 0 && !completed, ...(starts > 0 && { attemptId: attempt.id }) }]
        else if (at === '/v1/host/extensions/authorization' && req.method === 'POST') { assert.deepEqual(body, { key: attempt.key, method: 'browser' }); starts++; value = attempt }
        else if (at === '/v1/host/extensions/authorization/attempt-1') value = attempt
        else if (at === '/v1/host/extensions/authorization/attempt-1/answer') {
          assert.deepEqual(body, { promptId: 'callback-1', answer: redirect + '?code=synthetic-code&state=synthetic-state' })
          answers++; completed = true; attempt.status = 'authorized'; attempt.prompts = []; value = attempt
        } else throw Error('Unexpected request: ' + req.method + ' ' + at)
        res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
      } catch (error) { errors.push(String(error)); res.writeHead(500).end('{}') }
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    for (const native of [false, true]) {
      starts = 0; answers = 0; completed = false; started = false; attempt.status = 'running'
      attempt.prompts = [{ id: 'callback-1', kind: 'text', message: 'Sign in with your browser, then enter the complete address it ends on.', loopback: {
        authorizationUrl: 'https://accounts.example/authorize?redirect_uri=' + encodeURIComponent(redirect) + '&state=synthetic-state', redirectUri: redirect, state: 'synthetic-state',
      } }]
      const page = await browser.newPage({ locale: 'en-US' })
      page.setDefaultTimeout(5000); page.on('pageerror', error => errors.push(String(error)))
      await page.route('https://**/*', route => route.abort())
      await page.goto(`http://127.0.0.1:${server.address().port}/${native ? '?native' : ''}`)
      const card = page.getByRole('region', { name: 'Connect Gmail' })
      await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
      await page.getByRole('dialog').waitFor()
      await page.getByRole('button', { name: 'Close', exact: true }).click()
      assert.equal(starts, 1, 'chat POST creates the initial authorization attempt')
      await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
      await page.getByRole('dialog').waitFor()
      assert.equal(starts, 1)
      // Closing and reloading must reopen the same Host attempt.
      await page.getByRole('button', { name: 'Close', exact: true }).click()
      await page.reload()
      await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
      await page.getByRole('dialog').waitFor()
      assert.equal(starts, 1)
      if (native) await page.getByRole('button', { name: 'Continue in browser', exact: true }).click()
      else {
        const input = page.getByRole('dialog').getByRole('textbox')
        await input.fill(redirect + '?code=synthetic-code&state=other-attempt')
        await page.getByRole('button', { name: 'Continue', exact: true }).click()
        await page.getByText('This is not the address from this sign-in. Copy the full address of the page that did not load.').waitFor()
        assert.equal(answers, 0)
        await input.fill(redirect + '?code=synthetic-code&state=synthetic-state')
        await page.getByRole('button', { name: 'Continue', exact: true }).click()
      }
      // The window closes by itself and the card shows the account.
      await page.getByRole('region', { name: 'Google' }).getByText('Connected', { exact: true }).waitFor()
      assert.equal(answers, 1)
      await page.reload()
      await page.getByRole('region', { name: 'Google' }).getByText('Connected', { exact: true }).waitFor()
      await page.close()
    }
    // Connector MCP names are exact IDs, unlike plugin-prefixed server names.
    mcpMode = true; starts = 0; completed = false; started = false
    const page = await browser.newPage({ locale: 'en-US' }); page.setDefaultTimeout(5000)
    await page.goto(`http://127.0.0.1:${server.address().port}/`)
    const card = page.getByRole('region', { name: 'Connect Gmail' })
    await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
      await page.getByRole('dialog').waitFor()
      await page.getByRole('button', { name: 'Close', exact: true }).click()
    assert.equal(starts, 1, 'chat POST creates the initial MCP authorization attempt')
    await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
    await page.getByRole('dialog').waitFor()
    assert.equal(await page.getByRole('dialog').getByRole('link', { name: 'Continue in browser' }).getAttribute('href'), 'https://accounts.example/mcp')
    await page.getByRole('button', { name: 'Close', exact: true }).click()
    await page.reload()
    await card.getByRole('button', { name: 'Continue with Google', exact: true }).click()
    await page.getByRole('dialog').waitFor(); assert.equal(starts, 1)
    completed = true; mcpAttempt.phase = 'authorized'
    await page.getByRole('dialog').getByRole('button', { name: 'Refresh', exact: true }).click()
      // The window closes by itself and the card shows the account.
    await page.getByRole('region', { name: 'Google' }).getByText('Connected', { exact: true }).waitFor()
    await page.close()
    assert.ok(writes.every(row => row.at.startsWith('/v1/host/extensions/authorization') || row.at.endsWith('/notion/authorize') || row.at === '/v1/connectors/chat/saved-chat/saved-call'), 'no approval, chat message or connection settings writes')
    assert.deepEqual(errors, [])
    console.log('Connect OAuth journey passed: browser callback, native receiver, reopen, completion.')
  } finally {
    await browser?.close()
    if (server) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) }
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
