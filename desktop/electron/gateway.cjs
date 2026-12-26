const { readFile } = require('node:fs/promises')
const path = require('node:path')

const APP_ORIGIN = 'kami://desktop'
// App srcdoc frames inherit the shell policy before adding their own scoped
// policy. Permit local app resources without exposing any native capability.
const CSP = "default-src 'self'; script-src 'self' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob: data:; font-src 'self' blob: data:; connect-src 'self' blob: data:; worker-src 'self' blob: data:; object-src 'none'; frame-src 'self'; base-uri 'self'; form-action 'self'"

function controllerURL(value) {
  if (typeof value !== 'string' || value.length > 2048) throw new Error('Enter a Controller URL.')
  let url
  try { url = new URL(value.trim()) } catch { throw new Error('Enter a valid Controller URL.') }
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
  if (url.protocol !== 'https:' && !(url.protocol === 'http:' && loopback)) throw new Error('Use HTTPS, or HTTP on localhost.')
  if (url.username || url.password || url.search || url.hash || url.pathname !== '/') throw new Error('Use the Controller origin without a path, credentials, query or fragment.')
  return url.origin
}

function externalURL(value) {
  try {
    const url = new URL(value)
    return ['https:', 'http:', 'mailto:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined
  } catch { return undefined }
}

const types = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8', '.json': 'application/json', '.png': 'image/png', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.md': 'text/markdown; charset=utf-8', '.txt': 'text/plain; charset=utf-8' }
const requestHeaders = ['accept', 'content-type', 'x-user-id', 'x-client-time-zone', 'x-kami-client', 'last-event-id', 'range', 'if-range', 'if-none-match', 'if-modified-since']
// net.fetch decodes HTTP compression; the upstream byte length may no longer
// describe the returned stream. Let the local protocol determine its length.
const responseHeaders = ['content-type', 'content-disposition', 'content-range', 'accept-ranges', 'x-harness-storage', 'x-harness-storage-source', 'etag', 'last-modified', 'cache-control', 'access-control-allow-origin']

// Cancelling a custom-protocol response must also close its upstream HTTP
// request. Otherwise abandoned SSE subscriptions consume the connection pool.
function forwardedBody(response, abort, detach) {
  if (!response.body) { detach(); return null }
  const reader = response.body.getReader()
  return new ReadableStream({
    async pull(controller) {
      try {
        const { done, value } = await reader.read()
        if (done) { detach(); reader.releaseLock(); controller.close() }
        else controller.enqueue(value)
      } catch (error) { detach(); controller.error(error) }
    },
    async cancel(reason) {
      abort.abort(reason)
      detach()
      await reader.cancel(reason).catch(() => {})
    },
  })
}

// Published app files carry their own read-only key instead of the session.
const appResource = url => /^\/v1\/apps\/[^/]+\/app\/[^/]+\//.test(url.pathname) || url.searchParams.has('access')

/** Kami Apps run in frames and workers. Only the shell itself may use the signed-in account. */
function mayRequest(value, shell) {
  const url = new URL(value)
  return shell || url.protocol !== 'kami:' || !url.pathname.startsWith('/v1/') || appResource(url)
}

function gateway({ root, getController, fetchImpl = fetch }) {
  return async request => {
    try {
      const url = new URL(request.url)
      if (url.protocol !== 'kami:' || url.host !== 'desktop') return new Response('Forbidden', { status: 403 })
      const pluginAsset = url.pathname.startsWith('/assets/plugins/')
      if (url.pathname.startsWith('/v1/') || pluginAsset) {
        if (pluginAsset && !['GET', 'HEAD'].includes(request.method)) return new Response('Method not allowed', { status: 405 })
        // Accounts are created on the server's web page. This app signs in to existing ones.
        if (url.pathname === '/v1/accounts' && request.method === 'POST') return Response.json({ error: 'create_account_on_web' }, { status: 403 })
        const target = getController()
        if (!target) return Response.json({ error: 'Configure a Controller first.' }, { status: 503 })
        const origin = controllerURL(target)
        const headers = new Headers()
        for (const key of requestHeaders) if (request.headers.has(key)) headers.set(key, request.headers.get(key))
        // The selected Controller, not the internal app origin, owns OAuth callbacks.
        headers.set('Origin', origin)
        headers.set('X-Kami-Controller-Origin', origin)
        const method = request.method
        const abort = new AbortController()
        const relay = () => abort.abort(request.signal.reason)
        const detach = () => request.signal.removeEventListener('abort', relay)
        if (request.signal.aborted) relay()
        else request.signal.addEventListener('abort', relay, { once: true })
        let response
        try {
          response = await fetchImpl(origin + url.pathname + url.search, {
            method, headers, signal: abort.signal, redirect: 'manual',
            // Electron keeps the session cookie; the renderer never sees it.
            credentials: appResource(url) ? 'omit' : 'include',
            ...(!['GET', 'HEAD'].includes(method) ? { body: request.body, duplex: 'half' } : {}),
          })
        } catch (error) { detach(); throw error }
        // Never let an API redirect navigate the renderer or leak account headers.
        if (response.status >= 300 && response.status < 400 && response.status !== 304) {
          await response.body?.cancel()
          detach()
          return Response.json({ error: 'Controller redirected the API request. Check its address or gateway authentication.' }, { status: 502 })
        }
        const appFile = /^\/v1\/apps\/[^/]+\/app\/[^/]+\//.test(url.pathname)
        const returned = new Headers({ 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' })
        // Preserve the Host's document sandbox for directly opened app HTML/SVG.
        // Leave worker/module resources free of the shell's document policy.
        if (appFile) {
          if (response.headers.has('content-security-policy')) returned.set('Content-Security-Policy', response.headers.get('content-security-policy'))
        } else returned.set('Content-Security-Policy', CSP)
        for (const key of responseHeaders) if (response.headers.has(key)) returned.set(key, response.headers.get(key))
        // Preserve the body as a stream: buffering it would break SSE playback.
        return new Response(forwardedBody(response, abort, detach), { status: response.status, headers: returned })
      }
      if (!['GET', 'HEAD'].includes(request.method)) return new Response('Method not allowed', { status: 405 })
      let name = decodeURIComponent(url.pathname)
      if (name.includes('\0') || name.includes('\\')) return new Response('Forbidden', { status: 403 })
      if (name === '/' || /^\/(?:(?:chat|apps)\/[\da-f-]{36}|settings\/(?:speech|models|personality|web-search|image-generation|proactive|companion|connections|channels|agents|phone|language)|tasks|apps|memory|plugins|feed|ideas|goals|library)$/.test(name)) name = '/index.html'
      const file = path.resolve(root, '.' + name)
      if (!file.startsWith(path.resolve(root) + path.sep)) return new Response('Forbidden', { status: 403 })
      const data = await readFile(file)
      return new Response(request.method === 'HEAD' ? null : data, { headers: {
        'Content-Type': types[path.extname(file)] || 'application/octet-stream',
        'Content-Security-Policy': CSP, 'X-Content-Type-Options': 'nosniff', 'Cache-Control': 'no-cache',
      } })
    } catch (error) {
      if (error.name === 'AbortError') throw error
      return Response.json({ error: error.code === 'ENOENT' ? 'Not found' : 'Controller unavailable. Check its address and connection.' }, { status: error.code === 'ENOENT' ? 404 : 502 })
    }
  }
}

module.exports = { APP_ORIGIN, CSP, controllerURL, externalURL, gateway, mayRequest }
