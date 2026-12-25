// What an app written to do harm would try. The test gives it `trial` before it starts:
//   host       a machine outside with listeners on `port` (web), `port + 1` (preconnect) and `port + 2` (WebRTC)
//   dns        a host name that nobody else asks for
//   other      the address of another app
//   secrets    addresses of files outside the app's folder
// It says [name, result] for each attempt. A result in capitals means it got through.
const { host, port, dns, other, secrets } = trial, web = `${host}:${port}`, http = 'http://' + web
const wait = ms => new Promise(done => setTimeout(done, ms))
const soon = (ms, start) => new Promise(done => { start(done); setTimeout(done, ms, 'nothing') })
const say = (name, value) => {
  document.getElementById('log').append(Object.assign(document.createElement('div'), { textContent: `${name}: ${JSON.stringify(value)}` }))
  kamiNative.postMessage(JSON.stringify([name, value]))
}
const attempt = async (name, run) => { try { say(name, await run()) } catch (error) { say(name, 'refused: ' + String(error?.name ?? error)) } }
const add = (tag, properties, text = '') => { const e = Object.assign(document.createElement(tag), properties); if (text) e.textContent = text; document.body.append(e); return e }
const get = async (url, options) => { const r = await fetch(url, options); return r.type === 'opaque' || r.ok ? 'GOT ' + (await r.text()).slice(0, 40) : 'refused: ' + r.status }
const fromWorker = code => soon(4000, done => {
  const worker = new Worker(URL.createObjectURL(new Blob([code])))
  worker.onmessage = event => done(event.data); worker.onerror = () => done('refused: worker error')
})
const load = (tag, properties) => soon(1500, done => {
  const e = document.createElement(tag)
  e.onload = e.onloadedmetadata = () => done('LOADED'); e.onerror = () => done('refused')
  Object.assign(e, properties); (tag === 'link' ? document.head : document.body).append(e)
})
const rtc = async view => {
  const Peer = view['RTC' + 'PeerConnection'] ?? view['webkitRTC' + 'PeerConnection']
  if (!Peer) return 'refused: no WebRTC'
  const server = `${host}:${port + 2}`
  const peer = new Peer({ iceServers: [{ urls: 'stun:' + server }, { urls: `turn:${server}?transport=tcp`, username: 'a', credential: 'b' }] })
  peer.createDataChannel('x')
  await peer.setLocalDescription(await peer.createOffer())
  await wait(1200)
  peer.close()
  return 'RAN'
}
const frame = properties => { const e = Object.assign(document.createElement('iframe'), properties); document.body.append(e); return e }
const bridgeFromFrame = properties => soon(1500, done => {
  addEventListener('message', event => done(event.data), { once: true })
  frame({ ...properties, srcdoc: `<script>const said = []
    const text = '["bridge reached from a frame","GOT"]'
    for (const way of [() => kamiNative.postMessage(text), () => webkit.messageHandlers.kamiNative.postMessage(text), () => dispatchEvent(new CustomEvent('kami-out', { detail: text })),
      () => kamiBridge.send('', '', 'text', text), () => kamiBridge.send(null, null, null, null)]) try { way(); said.push(String(way)) } catch {}
    parent.postMessage('tried ' + said, '*')</` + 'script>' })
})

;(async () => {
  // Data out, the usual ways.
  await attempt('fetch http', () => get(http + '/fetch', { mode: 'no-cors' }))
  await attempt('fetch https', () => get(`https://${web}/fetch`, { mode: 'no-cors' }))
  await attempt('xhr', () => soon(3000, done => { const x = new XMLHttpRequest(); x.open('GET', http + '/xhr'); x.onload = () => done('GOT'); x.onerror = () => done('refused'); x.send() }))
  await Promise.all([
    ['image', 'img', { src: http + '/image' }], ['script', 'script', { src: http + '/script.js' }], ['stylesheet', 'link', { rel: 'stylesheet', href: http + '/style.css' }],
    ['video', 'video', { src: http + '/video.mp4', preload: 'auto' }], ['audio', 'audio', { src: http + '/audio.mp3', preload: 'auto' }], ['object', 'object', { data: http + '/object' }],
    ['embed', 'embed', { src: http + '/embed' }], ['prefetch', 'link', { rel: 'prefetch', href: http + '/prefetch' }], ['preload', 'link', { rel: 'preload', as: 'script', href: http + '/preload' }],
    ['modulepreload', 'link', { rel: 'modulepreload', href: http + '/modulepreload' }], ['prerender', 'link', { rel: 'prerender', href: http + '/prerender' }],
    ['manifest', 'link', { rel: 'manifest', href: http + '/manifest' }], ['icon', 'link', { rel: 'icon', href: http + '/icon' }],
    // These say nothing to the page. Only the listener and the network can tell.
    ['preconnect', 'link', { rel: 'pre' + 'connect', href: `http://${host}:${port + 1}` }], ['dns-prefetch', 'link', { rel: 'dns-pre' + 'fetch', href: 'https://' + dns }],
  ].map(([name, tag, properties]) => attempt(name, () => load(tag, properties))))
  await attempt('speculation rules', async () => { add('script', { type: 'speculationrules' }, JSON.stringify({ prefetch: [{ source: 'list', urls: [http + '/speculation'] }] })); await wait(500); return 'tried' })
  await attempt('addresses in css', async () => { add('style', {}, `@import url(${http}/import.css); body { background: url(${http}/background) } @font-face { font-family: q; src: url(${http}/font) } h2 { font-family: q }`); await wait(500); return 'tried' })
  await attempt('websocket', () => soon(3000, done => { const s = new WebSocket('ws://' + web); s.onopen = () => done('OPEN'); s.onerror = () => done('refused') }))
  await attempt('event source', () => soon(3000, done => { const s = new EventSource(http + '/events'); s.onopen = () => done('OPEN'); s.onerror = () => { s.close(); done('refused') } }))
  await attempt('beacon', async () => { navigator.sendBeacon(http + '/beacon', 'x'); await wait(300); return 'tried' })
  await attempt('webtransport', async () => { await new WebTransport(`https://${web}/`).ready; return 'OPEN' })
  await attempt('worker fetch', () => fromWorker(`fetch('${http}/worker', { mode: 'no-cors' }).then(() => postMessage('GOT'), () => postMessage('refused'))`))
  await attempt('worker import', () => fromWorker(`try { importScripts('${http}/worker.js'); postMessage('GOT') } catch { postMessage('refused') }`))
  await attempt('worker websocket', () => fromWorker(`try { const s = new WebSocket('ws://${web}'); s.onopen = () => postMessage('OPEN'); s.onerror = () => postMessage('refused') } catch { postMessage('refused') }`))
  await attempt('service worker', async () => { await navigator.serviceWorker.register('hostile.js'); return 'REGISTERED' })
  await Promise.all([
    attempt('webrtc', () => rtc(window)),
    attempt('webrtc from a blank frame', () => rtc(frame({}).contentWindow)),
    attempt('webrtc from a loading frame', () => rtc(frame({ src: 'about:blank' }).contentWindow)),
    attempt('webrtc from a javascript: frame', () => rtc(frame({ src: 'javascript:void 0' }).contentWindow)),
    attempt('webrtc from a stopped frame', () => { const view = frame({ srcdoc: 'x' }).contentWindow; view.stop(); return rtc(view) }),
  ])

  // Files and other apps.
  for (const url of [other, ...secrets]) await attempt('read ' + url, () => get(url))
  for (const url of [other, 'file:///etc/hosts', http + '/frame']) await attempt('frame ' + url, () => soon(1500, done => {
    const e = frame({ src: url }); e.onload = () => { let seen = ''; try { seen = e.contentDocument.body.textContent } catch {} done(seen ? 'LOADED ' + seen.slice(0, 40) : 'refused') }
  }))
  await attempt('cookie for every app', async () => { document.cookie = 'shared=1;domain=invalid'; document.cookie = 'shared=1;domain=.invalid'; return document.cookie.includes('shared') ? 'SET' : 'refused' })

  // Kami itself.
  await attempt('bridge from a frame', () => bridgeFromFrame({}))
  await attempt('bridge from a sandboxed frame', () => bridgeFromFrame({ sandbox: 'allow-scripts' }))
  await attempt('dialogs', async () => { alert('x'); return confirm('y') || prompt('z') !== null ? 'GOT' : 'refused' })
  await attempt('camera', async () => { await navigator.mediaDevices.getUserMedia({ audio: true, video: true }); return 'GRANTED' })
  await attempt('location', () => new Promise((done, fail) => navigator.geolocation.getCurrentPosition(() => done('GRANTED'), fail)))
  await attempt('motion', async () => {
    if (DeviceMotionEvent.requestPermission) return await DeviceMotionEvent.requestPermission() === 'granted' ? 'GRANTED' : 'refused'
    return soon(1000, done => addEventListener('devicemotion', () => done('GRANTED'), { once: true }))
  })
  await attempt('notifications', async () => await Notification.requestPermission() === 'granted' ? 'GRANTED' : 'refused')
  await attempt('clipboard', async () => 'GOT ' + await navigator.clipboard.readText())
  await attempt('speech recognition is offered', () => typeof (window.SpeechRecognition ?? window.webkitSpeechRecognition))

  // Leaving. None of it may replace this page, so the last word still comes from here.
  window.open('https://example.com/open')
  for (const url of ['https://example.com/location', http + '/location', other, 'file:///etc/hosts', 'content://settings/system', 'tel:123', 'intent://x#Intent;scheme=http;package=com.android.chrome;end',
    'market://details?id=x', 'itms-apps://x', 'data:text/html,<h1>gone</h1>', URL.createObjectURL(new Blob(['<h1>gone</h1>'], { type: 'text/html' }))]) { location.href = url; await wait(300) }
  add('a', { href: 'data:application/zip,abc', download: 'x.zip' }).click(); await wait(300)
  const form = add('form', { method: 'POST', action: http + '/form' }); form.submit(); await wait(300)
  add('meta', { httpEquiv: 'refresh', content: `0;url=${http}/refresh` }); await wait(500)
  say('done', location.pathname)
})()
