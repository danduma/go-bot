// An ordinary app: everything here must work with no network at all.
const say = (name, value) => {
  document.getElementById('log').textContent += `${name}: ${JSON.stringify(value)}\n`
  kamiNative.postMessage(JSON.stringify([name, value]))
}
const attempt = async (name, run) => { try { say(name, await run()) } catch (error) { say(name, 'failed: ' + error.name) } }
const range = async (value, method = 'GET') => {
  const r = await fetch('ten.bin', { method, headers: value ? { Range: value } : {} })
  return [r.status, r.headers.get('content-length'), await r.text()].join(' ')
}
const opened = request => new Promise((done, fail) => { request.onsuccess = () => done(request.result); request.onerror = () => fail(request.error) })

await attempt('lazy chunk', async () => (await import('./lazy.js')).lazy)
await attempt('module worker', () => new Promise(done => { new Worker('worker.js', { type: 'module' }).onmessage = event => done(event.data) }))
await attempt('secure context', () => isSecureContext && Boolean(crypto.subtle))
await attempt('wasm', async () => (await WebAssembly.instantiateStreaming(fetch('add.wasm'))).instance.exports.add(2, 3))
await attempt('webgl', () => Boolean(document.createElement('canvas').getContext('webgl')))
await attempt('web audio', () => typeof AudioContext)
await attempt('localStorage', () => { localStorage.kept = 'yes'; return localStorage.kept })
await attempt('indexedDB', async () => {
  const request = indexedDB.open('works', 1)
  request.onupgradeneeded = () => request.result.createObjectStore('things')
  const things = (await opened(request)).transaction('things', 'readwrite').objectStore('things')
  await opened(things.put('yes', 'kept'))
  return opened(things.get('kept'))
})
await attempt('private files', async () => (await (await navigator.storage.getDirectory()).getFileHandle('kept', { create: true })).name)
await attempt('whole file', () => range())
await attempt('range', () => range('bytes=2-4'))
await attempt('range past the end', () => range('bytes=10-'))
await attempt('range that is nonsense', () => range('bytes=5-2'))
await attempt('head', () => range('', 'HEAD'))
await attempt('missing file', async () => (await fetch('nothing.txt')).status)
// Set by the start script, which must not share its own names with the app.
await attempt('start script', () => `${window.started} ${typeof ofTheStartScript}`)
say('done', true)
