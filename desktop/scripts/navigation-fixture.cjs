const http = require('node:http')
const path = require('node:path')
const { startFixture } = require('./controller-fixture.cjs')
async function startNavigationFixture() {
  const names = ['Family Dashboard', 'Chess Training', 'Jolly Mall', 'Scotland Trip Planner', 'Reading room', ...Array.from({ length: 16 }, (_, i) => 'Personal space ' + (i + 1))]
  const types = ['dashboard', 'game', 'shopping', 'travel', 'reading']
  const rows = names.map((title, i) => ({ id: '40000000-0000-4000-8000-' + String(i + 1).padStart(12, '0'), title, type: types[i] || 'other', projectPath: 'spaces/' + (i + 1), published: true, pinned: i === 0, updatedAt: '2026-11-27T10:00:00Z' }))
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://localhost'), parts = url.pathname.split('/').filter(Boolean), id = parts[2], tail = parts[3]
    const reply = (value, status = 200) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(value)) }
    if (!id) return reply(rows)
    const row = rows.find(row => row.id === id)
    if (!row) return reply({ error: 'missing space' }, 404)
    if (!tail && req.method === 'PUT') { let body = ''; for await (const chunk of req) body += chunk; Object.assign(row, JSON.parse(body)); return reply(row) }
    if (!tail) return reply(row)
    if (tail === 'view') return reply({ space: row, data: { value: {}, updatedAt: row.updatedAt }, state: {}, html: '<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><style>body{margin:0;padding:32px;font-family:system-ui;background:#fff;color:#202024}small{color:#888;font-size:11px;letter-spacing:1px}h1{font-size:28px;font-weight:500;letter-spacing:-1px}p{color:#777;line-height:1.8;font-size:14px}.line{height:1px;background:#eee;margin:25px 0}</style></head><body><small>PERSONAL SPACE</small><h1>' + row.title + '</h1><p>Your ideas, plans and everyday notes.</p><div class="line"></div><p>This is an isolated navigation fixture.</p></body></html>' })
    return reply({ error: 'unexpected space request: ' + req.method + ' ' + url.pathname }, 404)
  })
  await new Promise(resolve => server.listen(0, '0.0.0.0', resolve))
  const fixture = await startFixture({ webRoot: path.resolve(__dirname, '../../frontend/dist'), spaceBackend: 'http://127.0.0.1:' + server.address().port })
  fixture.sessions[1].title = 'Project notes'
  for (const [i, title] of ['Weekly review', 'Reading list', 'Travel ideas', ...Array.from({ length: 24 }, (_, i) => 'Conversation ' + (i + 1))].entries()) fixture.sessions.push({ sessionId: '30000000-0000-4000-8000-' + String(i + 1).padStart(12, '0'), title, createdAt: '2026-11-27T10:00:00Z' })
  return { ...fixture, spaces: rows, async close() { await fixture.close(); server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) } }
}
module.exports = { startNavigationFixture }
if (require.main === module) startNavigationFixture().then(fixture => { console.log(fixture.origin); for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, async () => { await fixture.close(); process.exit(0) }) })
