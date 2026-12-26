// The Host of frontend/tests/agentsJourney.cjs for a phone: with a sign-in, and with a page of its own for
// the browser. Nothing here reaches an account, a model or an outside service.
// It is a process of its own, because the phone is inspected synchronously. Controls arrive as messages.
const http = require('node:http')
const { fakeHost, main } = require('../../frontend/tests/agentsJourney.cjs')

const host = fakeHost(), user = 'marlo', token = 'synthetic-phone'
let origin = ''
const page = '<!doctype html><meta name="viewport" content="width=device-width"><title>Test sign-in</title><h1>Test sign-in page</h1>'

function answer(method, url, body) {
  const at = url.pathname
  if (at === '/v1/session') return method === 'DELETE' ? [204] : { userId: body.userId, token, appAccess: '' }
  if (at === '/readyz') return {}
  if (at === '/v1/host') return { status: 'running' }
  if (at === '/v1/board/notices') return { latest: 0, notices: [] }
  const [, id] = /^\/v1\/agents\/sign-ins\/([^/]+)\/code$/.exec(at) ?? []
  if (id) { host.codes.push(body.code); return host.signIn(id, { state: 'checking' }, 'checking').signIn }
  const result = host.answer(method, url, body)
  // The browser of the phone must not look for the pages that the sign-ins name.
  for (const { signIn } of host.accounts) if (signIn?.url && !signIn.url.startsWith(origin)) signIn.url = origin + '/test-sign-in'
  return result
}

const server = http.createServer(async (request, response) => {
  const url = new URL(request.url, 'http://127.0.0.1')
  if (url.pathname === '/test-sign-in') { response.writeHead(200, { 'Content-Type': 'text/html' }).end(page); return }
  let text = ''; for await (const chunk of request) text += chunk
  const reply = (status, value) => response.writeHead(status, { 'Content-Type': 'application/json' }).end(status === 204 ? undefined : JSON.stringify(value))
  if (!['/readyz', '/v1/session'].includes(url.pathname) && request.headers.authorization !== 'Bearer ' + token) { reply(401, { error: 'sign_in_required' }); return }
  if (url.pathname === '/v1/host/stream') { host.stream(request, response, url); return }
  const result = answer(request.method, url, /json/.test(request.headers['content-type']) && text ? JSON.parse(text) : undefined)
  if (Array.isArray(result) && typeof result[0] === 'number') reply(...result)
  else reply(200, result)
})

const controls = {
  /** The CLI is installed and shows its page, for Codex with a code to type there. */
  link: ({ id, userCode }) => host.signIn(id, { state: 'waiting', url: origin + '/test-sign-in', userCode }, 'link'),
  signedIn({ id }) {
    const account = host.signIn(id, { state: 'done' })
    Object.assign(account, { signedIn: true, quota: { known: true, plan: 'Plus', blocked: false, windows: [{ name: '5h', usedPercent: 38, resetsAt: new Date(Date.now() + 3600e3).toISOString() }] } })
    account.account.login = { name: 'me@example.invalid', plan: 'Plus' }
    host.signIn(id, {}, 'completed')
  },
  hold: () => host.hold(), begin: () => host.begin(), permit: () => host.permit(),
  codes: () => host.codes,
}
process.on('message', message => { const result = controls[message.type](message); process.send({ result: message.type === 'codes' ? result : undefined }) })

server.listen(0, '127.0.0.1', () => { origin = 'http://127.0.0.1:' + server.address().port; console.log(origin) })
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => { server.closeAllConnections(); server.close(() => process.exit(0)) })
module.exports = { user, main }
