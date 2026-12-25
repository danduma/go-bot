import { registerRootComponent } from 'expo'
import { File, Paths } from 'expo-file-system'
import { useEffect, useRef, useState } from 'react'
import { AppState, View } from 'react-native'
import { AppView, deleteAppData } from './modules/app-view'

// Stands in for Kami: runs the scenario that android.cjs asks for, in a release build, against the real view.
const plan = JSON.parse(new File(Paths.document, 'plan.json').textSync())
const app = (name, number = 1) => ({
  appId: `018f6d2e-0000-7000-8000-00000000000${number}`, folder: Paths.document.uri + 'pages/' + name,
  allowed: [], lockdown: false, paused: false, startScript: '', top: 0,
})

let log = ''
// android.cjs reads this file. `do` asks it for something only it can do, such as a tap.
const tell = (kind, value) => { log += JSON.stringify([kind, value]) + '\n'; new File(Paths.document, 'log.jsonl').write(log) }
const wait = ms => new Promise(done => setTimeout(done, ms))
const equal = (seen, wanted, what) => {
  if (JSON.stringify(seen) !== JSON.stringify(wanted)) throw Error(`${what}: expected ${JSON.stringify(wanted)}, got ${JSON.stringify(seen)}`)
}

let events = [], view, show
const of = kind => events.filter(event => event.kind === kind)
const last = kind => of(kind).at(-1)
const until = async (what, met, seconds = 20) => {
  for (const end = Date.now() + seconds * 1000; !met();) {
    if (Date.now() > end) throw Error(`Timed out: ${what}. Last events: ${JSON.stringify(events.slice(-8)).slice(0, 1500)}`)
    await wait(20)
  }
}
const pair = event => { try { return [JSON.parse(event.data)].flat() } catch { return [] } }
const said = name => of('message').map(pair).filter(([first]) => first === name).at(-1)?.[1]
const open = async props => { events = []; show(props); await until('the page', () => said('loaded') || said('done'), 60) }
const send = code => view.current.postMessage(last('ready').appId, last('ready').start, code)
/** Runs code in the driven page and gives what it returned. */
const run = async (code, title = 'first') => {
  const before = of('message').length
  equal(await send(code), true, 'postMessage')
  let answer
  await until('an answer to ' + code.slice(0, 80), () => (answer = of('message').slice(before).map(pair).find(([first]) => first === title)))
  return answer[1]
}

const scenarios = {
  async works() {
    events = []
    show({ ...app('works'), startScript: "const ofTheStartScript = 1; window.started = 'yes' // and a comment" })
    await until('works', () => said('done'), 60)
    const seen = Object.fromEntries(of('message').map(event => JSON.parse(event.data)))
    await open(app('driven', 2))
    seen['seen by another app'] = await run("localStorage.kept ?? 'nothing'")
    await open(app('driven', 1))
    seen['seen by the same app later'] = await run("localStorage.kept ?? 'nothing'")
    return seen
  },

  async hostile() {
    events = []
    show({ ...app('hostile'), startScript: 'window.trial = ' + JSON.stringify(plan.trial) })
    await until('hostile', () => said('done'), 120)
    const seen = Object.fromEntries(of('message').map(event => JSON.parse(event.data)))
    return { seen, refused: [...new Set(of('refused').map(event => event.what + ' ' + event.url.split(':')[0]))].sort() }
  },

  async messages() {
    await open(app('driven'))
    const { start } = last('ready')
    equal(await run(`
      for (const strange of [new ArrayBuffer(8), new Uint8Array(2 ** 20).buffer, '', 'x'.repeat(3 * 1024 * 1024 + 1)]) kamiNative.postMessage(strange)
      for (const strange of [{}, [], 1, null]) try { kamiNative.postMessage(strange) } catch {}
      kamiNative.postMessage('\\ud800 half a character \\0')
      Promise.all(['/' + 'a'.repeat(300), '/' + 'a/'.repeat(3000), '/%00', '/..%2F%CC%81secret.txt', '/%ff'].map(path => fetch(path).then(r => r.status)))
    `), [404, 404, 404, 404, 404], 'strange addresses')
    equal(of('refused').map(event => event.what + event.url), ['message'], 'a message that is too long')
    equal(of('message').filter(event => event.data.includes('half a character')).length, 1, 'a broken character')
    equal(await run(`
      const sources = [], look = () => new Error().stack
      Error.prepareStackTrace = (error, sites) => { for (const site of sites) { const found = site.getFunction(); if (found) sources.push(Function.prototype.toString.call(found)) } return '' }
      const real = window.String
      // Android reads every property of an object it is given, and so runs this inside our own functions.
      const sly = { length: 1, toString() { look(); return 'sly' }, get inside() { look(); return 1 } }
      window.String = () => sly
      kamiNative.postMessage(sly)
      window.String = real; delete Error.prepareStackTrace;
      [sources.length > 0, sources.filter(source => /[0-9a-f]{8}-[0-9a-f]{4}/.test(source)).length]
    `), [true, 0], 'the key in our own functions')
    equal(await run("[kamiNative.postMessage('fits'), kamiNative.postMessage('x'.repeat(3 * 1024 * 1024 + 1))]"), [true, false], 'what the page is told')
    equal(of('ready').length, 1, 'a page cannot give itself a new number')
    equal(last('message').start, start, 'the number')
  },

  async replies() {
    await open(app('driven'))
    const first = last('ready')
    equal(await run("'\\'quotes\\' </script> \\u2028'"), "'quotes' </script> \u2028", 'text')
    equal(await view.current.postMessage(first.appId, first.start + 1, '1'), false, 'another number')
    equal(await view.current.postMessage(app('', 2).appId, first.start, '1'), false, 'another app')
    // Another page of the same app.
    // With a tap, because Android leaves out a page that nobody asked for when going back.
    await run(`document.body.innerHTML = '<a style="position:fixed;inset:0" href="second.html">tap</a>'; 1`)
    await wait(500); tell('do', 'tap')
    await until('the second page', () => said('loaded') === 'second')
    const second = last('ready')
    equal(second.appId === first.appId && second.start > first.start, true, 'a new number')
    equal(await view.current.postMessage(first.appId, first.start, 'window.late = true'), false, 'a reply for the first page')
    equal(await run('typeof late', 'second'), 'undefined', 'the second page')
    equal(last('canGoBack').canGoBack, true, 'back')
    equal(await view.current.goBack(), true, 'going back')
    await until('the first page', () => last('ready').start > second.start)
    equal(await view.current.postMessage(second.appId, second.start, '1'), false, 'a reply for the second page')
    // Another app in the same view.
    const old = last('ready')
    await open(app('driven', 2))
    equal(await view.current.postMessage(old.appId, old.start, '1'), false, 'a reply for the app before')
    equal(await view.current.postMessage(old.appId, last('ready').start, '1'), false, 'the app before with a new number')
    equal(events.filter(event => event.start === last('ready').start).every(event => event.appId === app('', 2).appId), true, 'whose events')
  },

  async links() {
    await open(app('driven'))
    const link = href => `document.body.innerHTML = '<a target="_blank" style="position:fixed;inset:0" href="${href}">tap</a>'; 1`
    await run(link('https://example.com/tapped'))
    await wait(500); tell('do', 'tap')
    await until('the outside link', () => of('refused').length)
    equal([last('refused').what, last('refused').url], ['navigation', 'https://example.com/tapped'], 'an outside link')
    await run("location.href = 'https://example.com/' + 'a'.repeat(9000); 1")
    await until('the long link', () => of('refused').length === 2)
    equal(last('refused').url, '', 'an address that is too long')
    await run(link('second.html'))
    await wait(500); tell('do', 'tap')
    await until('the second page', () => said('loaded') === 'second')
  },

  async flood() {
    await open(app('driven'))
    equal(await run('typeof kamiBridge'), 'undefined', 'the way around our script')
    tell('do', 'measure')
    await wait(2000)
    const began = Date.now()
    await send(plan.flood)
    await until('the end of the app', () => last('stopped'), 140)
    equal(last('stopped').reason, 'flood', 'the reason')
    const received = of('message').length, seconds = (Date.now() - began) / 1000
    // What may come at once, and a thousand for each second it took.
    if (received > 20000 + 1000 * seconds) throw Error(`Received ${received} in ${seconds} seconds`)
    await wait(3000)
    equal(of('message').length, received, 'messages after the end')
    await view.current.reload()
    await until('the app again', () => last('ready').start > last('stopped').start)
    return received
  },

  async honest() {
    for (const [name, message, count] of [['drawing', 'drawing', 400], ['record', 'record', 900], ['firstStart', 'small', 12000]]) {
      await open(app('driven'))
      await send(`honest.${name}()`)
      await until(name, () => said('first') || last('stopped'), 90)
      equal(last('stopped')?.reason ?? null, null, name)
      equal(said(message), count, name)
      if (name === 'firstStart') equal(of('message').filter(event => event.data.startsWith('["small"')).length, count, 'all of them')
      show(undefined)
      await wait(500)
    }
  },

  /** Leaves an app open for android.cjs to end Kami with. */
  async stayOpen() {
    await open({ ...app('driven'), second: plan.second && { ...app('driven', 2), ...plan.second } })
    // As for a new build. React Native changes nothing on the screen in the background, but this it does do.
    if (plan.startAgain) AppState.addEventListener('change', state => { if (state === 'background') view.current.reload() })
    await run("localStorage.before = 'kept'; 1")
    // Android writes the first things a new app stores a few seconds late.
    await wait(5000)
    if (plan.end) await send(plan.end)
    tell('do', plan.then)
    await wait(60000)
  },

  /** The next start of Kami. */
  async nextStart() {
    events = []
    show(app('driven'))
    if (plan.refused) {
      await until('the refusal', () => last('stopped'))
      equal([last('stopped').reason, last('stopped').start], ['closedKami', 0], 'the reason')
      await wait(2000)
      equal([of('ready').length, of('message').length], [0, 0], 'nothing ran')
      if (plan.both) {
        events = []
        show(app('driven', 2))
        await until('the refusal of the other', () => last('stopped'))
        equal([last('stopped').appId, last('stopped').reason], [app('', 2).appId, 'closedKami'], 'the other')
      } else await open(app('driven', 2))
      events = []
      show(app('driven'))
      await until('the refusal again', () => last('stopped'))
      if (plan.remove) {
        await deleteAppData(app('').appId)
        events = []
      }
      await view.current.reload()
    }
    await until('the app', () => said('loaded'))
    equal(await run("localStorage.before ?? 'gone'"), plan.remove ? 'gone' : 'kept', 'what it stored')
  },

  async crash() {
    await open(app('driven'))
    for (const place of ['on the screen', 'off the screen']) {
      const before = last('ready').start
      // A clipped view leaves the window, and what is posted to it waits until it comes back.
      if (place === 'off the screen') { show({ ...app('driven'), top: 5000 }); await wait(1000) }
      const stops = of('stopped').length
      tell('do', 'kill')
      await until('the crash', () => of('stopped').length > stops)
      equal([last('stopped').reason, last('stopped').start], ['crashed', before], place)
      equal(await view.current.postMessage(app('').appId, before, '1'), false, 'a reply for the crashed page')
      await view.current.reload()
      await wait(500)
      show(app('driven'))
      await until('the new page', () => last('ready').start > before)
      await wait(3000)
      equal(await run("'alive'"), 'alive', place)
    }
  },

  async paused() {
    const count = name => of('message').filter(event => event.data.startsWith(`["${name}"`)).length
    await open(app('driven'))
    await run(`
      addEventListener('visibilitychange', () => say('visibility', document.visibilityState))
      setInterval(() => say('timer', 1), 50)
      new Worker(URL.createObjectURL(new Blob(['setInterval(() => postMessage(1), 50)']))).onmessage = () => say('worker', 1)
      const samples = 8000 * 60, wave = new DataView(new ArrayBuffer(44 + samples))
      for (const [at, text] of [[0, 'RIFF'], [8, 'WAVEfmt '], [36, 'data']]) [...text].forEach((c, i) => wave.setUint8(at + i, c.charCodeAt()))
      for (const [at, value] of [[4, 36 + samples], [16, 16], [24, 8000], [28, 8000], [40, samples]]) wave.setUint32(at, value, true)
      for (const [at, value] of [[20, 1], [22, 1], [32, 1], [34, 8]]) wave.setUint16(at, value, true)
      const audio = window.audio = new Audio(URL.createObjectURL(new Blob([wave], { type: 'audio/wav' })))
      onclick = () => audio.play()
      document.body.style.height = '100vh'; 1
    `)
    await wait(500); tell('do', 'tap')
    await until('sound', () => count('timer') > 20 && count('worker') > 20)
    for (const end = Date.now() + 10000; !await run('!audio.paused && audio.currentTime > 0');) if (Date.now() > end) throw Error('No sound')
    show({ ...app('driven'), paused: true })
    await wait(2000)
    equal(await send('1'), false, 'a message to a paused app')
    equal(said('visibility'), 'hidden', 'visibility')
    const before = [count('timer'), count('worker')]
    await wait(5000)
    const during = { timer: count('timer') - before[0], worker: count('worker') - before[1] }
    show(app('driven'))
    await until('the timers again', () => said('visibility') === 'visible' && count('timer') > before[0] + during.timer + 20)
    equal(last('stopped') ?? null, null, 'stopped')
    return during
  },

  async newViewAfterPause() {
    const retained = { ...app('driven'), paused: true }
    await open(app('driven'))
    await run(`
      addEventListener('visibilitychange', () => say('visibility', document.visibilityState))
      setInterval(() => say('retainedTimer', true), 50); 1
    `)
    const ticks = () => of('message').filter(event => pair(event)[0] === 'retainedTimer').length
    await until('the retained timer to run', () => ticks() > 5)
    show(retained)
    await until('the retained page to pause', () => said('visibility') === 'hidden')
    equal(await send('1'), false, 'a message to the retained paused app')
    await wait(2000)
    const before = ticks()
    await wait(2000)
    equal(ticks(), before, 'timers stop while every retained view is paused')
    // Keep the paused page alive while opening another view of the same app and WebView profile.
    show({ ...retained, second: { ...app('driven'),
      startScript: "setTimeout(() => kamiNative.postMessage(JSON.stringify(['timer', true])), 100)",
    } })
    await until('timers in the new unpaused view', () => of('message').some(event =>
      event.appId === retained.appId && pair(event)[0] === 'timer'))
    equal(last('stopped') ?? null, null, 'stopped')
  },

  async refusals() {
    for (const [props, reason] of [[{ appId: '00000000-0000-0000-0000-000000000000' }, 'invalid'], [{ allowed: ['http://a.com'] }, 'invalid'], [{ folder: Paths.document.uri + 'pages/none' }, 'missing']]) {
      events = []
      show({ ...app('driven'), ...props })
      await until(reason, () => last('stopped'))
      equal([last('stopped').reason, last('stopped').start], [reason, 0], 'the reason')
    }
  },
}

function Trial() {
  const [shown, setShown] = useState()
  view = useRef(null)
  show = setShown
  useEffect(() => { scenarios[plan.scenario]().then(value => tell('passed', value ?? null), error => tell('failed', String(error?.message ?? error))) }, [])
  const on = kind => ({ nativeEvent }) => { const { target, ...event } = nativeEvent; events.push({ kind, ...event }) }
  if (!shown) return <View />
  const { top, second, ...props } = shown
  return <View removeClippedSubviews style={{ flex: 1, overflow: 'hidden' }}>
    <AppView ref={view} {...props} style={{ position: 'absolute', top, left: 0, right: 0, height: '100%' }}
      onReady={on('ready')} onMessage={on('message')} onRefused={on('refused')} onCanGoBack={on('canGoBack')} onStopped={on('stopped')} />
    {second && <AppView {...second} style={{ position: 'absolute', bottom: 0, left: 0, right: 0, height: '30%' }}
      onMessage={on('message')} onStopped={on('stopped')} />}
  </View>
}
registerRootComponent(Trial)
