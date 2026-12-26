// Opens a build that is not published yet in Chromium, at phone size, light and dark, and
// prints what happened as one line of JSON. The Host serves the build at the given address.
import { spawn } from 'node:child_process'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'

const [address, sdk, chromium] = process.argv.slice(2)
const { mediaDocument } = await import(pathToFileURL(join(sdk, 'document.ts')).href)
const phone = { width: 390, height: 844 }
const loadPatience = 15_000, blankPatience = 5_000, settling = 1_000
const pause = time => new Promise(done => setTimeout(done, time))

// The colours of Kami itself, as in frontend/src/styles/shell.css.
const colours = {
  light: { canvas: '#ffffff', surface: '#f8f8fa', raised: '#f3f3f6', ink: '#202024', muted: '#74747d', line: '#eaeaf0', accent: '#7863be', accentSoft: '#f0ebfc', button: '#202024', buttonText: '#ffffff', danger: '#b5404d', dangerSoft: '#fff0f1' },
  dark: { canvas: '#141416', surface: '#1b1b1e', raised: '#222226', ink: '#ececf1', muted: '#a0a0aa', line: '#303037', accent: '#baa8f2', accentSoft: '#30293f', button: '#eeedf4', buttonText: '#202024', danger: '#ef929b', dangerSoft: '#382329' },
}

// Commands go through a pipe and not a port, so no other program can use this browser.
const browser = spawn(chromium, [
  '--headless', '--no-sandbox', '--remote-debugging-pipe', '--user-data-dir=' + mkdtempSync(join(tmpdir(), 'browser-')),
  '--password-store=basic', '--use-mock-keychain', // Otherwise it may wait for the keyring of a person.
  '--no-first-run', '--no-default-browser-check', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-component-update', '--disable-sync',
  '--use-angle=swiftshader', '--enable-unsafe-swiftshader', // There is no graphics card, and apps may use WebGL.
  '--autoplay-policy=no-user-gesture-required', '--mute-audio', '--hide-scrollbars',
  // In a process of its own the app's frame starts light, and turns dark only after its first scripts.
  '--disable-features=IsolateSandboxedIframes',
  '--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1', 'about:blank',
], { stdio: ['ignore', 'ignore', 'inherit', 'pipe', 'pipe'] })
const ended = new Promise((_, fail) => {
  browser.once('error', fail)
  browser.once('exit', (code, signal) => fail(Error('Chromium ended with ' + (signal ?? 'code ' + code))))
})
ended.catch(() => {})
browser.stdio[3].on('error', () => {}) // Its end is what `ended` reports.

const answers = new Map(), listeners = new Set()
let last = 0, rest = Buffer.alloc(0)
browser.stdio[4].on('data', data => {
  rest = Buffer.concat([rest, data])
  for (let end; (end = rest.indexOf(0)) >= 0; rest = rest.subarray(end + 1)) {
    const message = JSON.parse(rest.subarray(0, end).toString())
    if (!message.id) { for (const listener of [...listeners]) listener(message); continue }
    const { done, fail } = answers.get(message.id)
    answers.delete(message.id)
    message.error ? fail(Error(message.error.message)) : done(message.result)
  }
})
const send = (method, params = {}, sessionId) => Promise.race([ended, new Promise((done, fail) => {
  answers.set(++last, { done, fail })
  browser.stdio[3].write(JSON.stringify({ id: last, method, params, sessionId }) + '\0')
})])

const files = new URL(`v1/apps/${process.env.KAMI_APP}/app/-/builds/new/files/`, address).href
const origin = new URL(address).origin
const tidy = text => String(text).replace(/data:text\/javascript\S*?(?=:\d+:\d+)/g, 'page').split(files).join('').split(origin).join('').slice(0, 1500)

/** Opens the build once, and returns what went wrong and a picture. */
async function look(html, theme) {
  const thrown = new Map(), frames = new Map(), problems = []
  let crashed = false
  const { targetId } = await send('Target.createTarget', { url: 'about:blank' })
  const { sessionId: page } = await send('Target.attachToTarget', { targetId, flatten: true })
  const sessions = new Set([page])
  // Chromium may still give frames and workers a process of their own. Each waits
  // until it is watched, so that nothing is missed.
  const follow = session => Promise.allSettled([
    send('Runtime.enable', {}, session), send('Inspector.enable', {}, session),
    send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }] }, session),
    send('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: true, flatten: true }, session),
    send('Runtime.runIfWaitingForDebugger', {}, session), // Some of the others are answered only after this.
  ])
  const listener = ({ method, params, sessionId }) => {
    if (!sessions.has(sessionId)) return
    switch (method) {
      case 'Target.attachedToTarget': sessions.add(params.sessionId); void follow(params.sessionId); break
      case 'Runtime.executionContextCreated':
        if (params.context.auxData?.isDefault) frames.set(sessionId + params.context.id, { sessionId, contextId: params.context.id })
        break
      case 'Runtime.executionContextDestroyed': frames.delete(sessionId + params.executionContextId); break
      case 'Runtime.exceptionThrown': thrown.set(sessionId + params.exceptionDetails.exceptionId, params.exceptionDetails); break
      case 'Runtime.exceptionRevoked': thrown.delete(sessionId + params.exceptionId); break
      case 'Inspector.targetCrashed': crashed = true; break
    }
  }
  listeners.add(listener)
  const run = async (expression, frame = { sessionId: page }) => {
    const { result, exceptionDetails } = await send('Runtime.evaluate', { expression, contextId: frame.contextId, awaitPromise: true, returnByValue: true }, frame.sessionId)
    if (exceptionDetails) throw Error(exceptionDetails.exception?.description ?? exceptionDetails.text)
    return result.value
  }
  const within = (time, work) => {
    let timer
    return Promise.race([work, new Promise(done => { timer = setTimeout(done, time) })]).finally(() => clearTimeout(timer))
  }
  const photograph = async () => (await within(loadPatience, send('Page.captureScreenshot', { format: 'png' }, page)))?.data

  await follow(page)
  await send('Page.enable', {}, page)
  await send('Emulation.setDeviceMetricsOverride', { ...phone, deviceScaleFactor: 1, mobile: true }, page)
  await send('Emulation.setTouchEmulationEnabled', { enabled: true }, page)
  const opened = new Promise(done => listeners.add(function wait({ method, sessionId }) {
    if (method === 'Page.loadEventFired' && sessionId === page) { listeners.delete(wait); done() }
  }))
  await send('Page.navigate', { url: address }, page)
  await opened

  const environment = { dark: theme === 'dark', colors: colours[theme], safeArea: { top: 0, right: 0, bottom: 0, left: 0 }, textScale: 1, language: 'en', reducedMotion: false }
  const document = mediaDocument(html, { baseURL: new URL(`v1/apps/${process.env.KAMI_APP}/assets/`, address).href, query: 'access=-', build: 'new', preview: false }, environment)
    // Before any script of the author. Requests that the policy stops are seen nowhere else.
    .replace('<script>', () => `<script>addEventListener('securitypolicyviolation',e=>parent.postMessage({channel:'kami-check',address:e.blockedURI,kind:e.effectiveDirective},'*'));</script><script>`)
  const loaded = await within(loadPatience, run(`show(${JSON.stringify(document)})`))
  let picture
  if (crashed) problems.push('the page crashed')
  else if (!loaded) problems.push(`the page did not finish loading in ${loadPatience / 1000} seconds`)
  else {
    await pause(settling)
    let blank = true
    for (const start = Date.now(); blank && !thrown.size && !crashed; await pause(500)) {
      picture = await photograph()
      const single = picture && await within(loadPatience, run(`oneColour(${JSON.stringify(picture)})`))
      if (single === undefined) { problems.push('the page stopped answering'); break }
      blank = single
      if (!blank) break
      // An empty canvas is something to draw on, and a page may wait for an answer that
      // is not given here. Neither says that the build is broken.
      const canvases = [...frames.values()].map(frame => within(2_000, run(`!!document.querySelector('canvas')`, frame).catch(() => false)))
      if (await within(2_000, run('waiting.size')) || (await Promise.all(canvases)).some(Boolean)) break
      if (Date.now() - start > blankPatience) { problems.push('the page stays blank'); break }
    }
    if (crashed) problems.push('the page crashed')
    else if (!problems.length) picture = await photograph() ?? picture
  }
  for (const details of thrown.values()) {
    const text = details.exception?.description ?? (details.exception && 'value' in details.exception ? String(details.exception.value) : details.text)
    // What the page itself gave up, as in the clients' own reports.
    if (/^AbortError\b/.test(text)) continue
    const place = details.url && !text.includes(details.url) ? `\n    at ${details.url}:${details.lineNumber + 1}:${details.columnNumber + 1}` : ''
    problems.push(tidy(text + place))
  }
  // A picture or font from elsewhere is missed by the eye only. Without its code or styles a page does not work.
  const stopped = loaded && !crashed && await within(2_000, run('stopped')) || []
  const outside = new Set(stopped.filter(({ address, kind }) => address.startsWith(origin) || /^(script|style|worker)/.test(kind) && /^https?:/.test(address)).map(({ address }) => address))
  listeners.delete(listener)
  await within(5_000, send('Target.closeTarget', { targetId }))
  return { theme, loaded: Boolean(loaded), problems: [...new Set(problems)], outside: [...outside].map(url => url.replace(origin, '')), picture }
}

try {
  const { html } = await (await fetch(new URL('document', address))).json()
  const looks = []
  for (const theme of ['light', 'dark']) {
    looks.push(await look(html, theme))
    if (!looks[0].loaded) break // It would only take as long again.
  }
  process.stdout.write(JSON.stringify(looks) + '\n')
} catch (error) {
  process.exitCode = 1
  console.error(error.message)
} finally {
  browser.kill('SIGKILL')
  await ended.catch(() => {}) // So that its files can be removed.
}
