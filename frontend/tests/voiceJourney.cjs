// Targeted settings and voice call journey: real speech HTTP handler and disk, no audio/provider calls.
// Run: node frontend/tests/voiceJourney.cjs
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { spawn } = require('node:child_process')
const { once } = require('node:events')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..')

async function main() {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-speech-journey-'))
  let host, vite, browser, page
  const errors = []
  try {
    await fs.writeFile(path.join(work, 'go.mod'), `module kami/speechqa\n\ngo 1.26.0\nrequire kami v0.0.0\nreplace kami => ${JSON.stringify(root)}\n`)
    await fs.writeFile(path.join(work, 'main.go'), `package main
import("fmt";"net";"net/http";"os";"os/signal";"context";"kami/internal/speech")
func main(){ s,err:=speech.Open(os.Args[1]);if err!=nil{panic(err)};l,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{panic(err)};server:=&http.Server{Handler:s.Handler()};ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt);defer stop();go server.Serve(l);fmt.Println("http://"+l.Addr().String());<-ctx.Done();server.Close() }
`)
    const build = spawn('go', ['build', '-mod=mod', '-o', path.join(work, 'host'), '.'], { cwd: work, env: { ...process.env, GOTOOLCHAIN: 'go1.26.12', GOFLAGS: '-p=4' }, stdio: ['ignore', 'pipe', 'pipe'] })
    let buildError = ''; build.stderr.on('data', data => { buildError += data })
    const [code] = await once(build, 'exit'); assert.equal(code, 0, buildError)
    host = spawn(path.join(work, 'host'), [path.join(work, 'speech.json')], { stdio: ['ignore', 'pipe', 'inherit'] })
    const [ready] = await once(host.stdout, 'data'), backend = ready.toString().trim()
    await fs.writeFile(path.join(work, 'index.html'), '<html><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(path.join(work, 'entry.tsx'), `import React, { useState } from 'react';import {createRoot} from 'react-dom/client';import {LocaleProvider} from ${JSON.stringify(root+'/frontend/src/locale.tsx')};import {Speech} from ${JSON.stringify(root+'/frontend/src/settings/Speech.tsx')};import {VoiceCall} from ${JSON.stringify(root+'/frontend/src/chat/VoiceCall.tsx')};import ${JSON.stringify(root+'/frontend/src/styles/app.css')};function Journey(){const[open,setOpen]=useState(true),[call,setCall]=useState(false);return <LocaleProvider><button onClick={()=>setCall(true)}>Call</button>{call&&<VoiceCall busy={false} send={async text=>{window.sent.push(text);return false}} close={()=>setCall(false)}/>}<button onClick={()=>setOpen(!open)}>Toggle settings</button>{open&&<Speech userId="speech-qa"/>}</LocaleProvider>};createRoot(document.getElementById('root')).render(<Journey/>);`)
    const { build: buildWeb, preview } = await import(pathToFileURL(path.join(root, 'frontend/node_modules/vite/dist/node/index.js')))
    const config = { configFile: false, root: work, resolve: { alias: { 'react-dom': path.join(root,'frontend/node_modules/react-dom'), react: path.join(root,'frontend/node_modules/react') } }, build: { outDir: path.join(work,'dist') }, preview: { host: '127.0.0.1', port: 0, proxy: { '/v1/speech': backend } } }
    await buildWeb(config)
    const previewServer = await preview(config)
    vite = { resolvedUrls: previewServer.resolvedUrls, close: async () => { previewServer.httpServer.closeAllConnections(); await new Promise(resolve => previewServer.httpServer.close(resolve)) } }
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH ? { executablePath:process.env.CHROME_PATH } : {}) })
    page = await browser.newPage({ locale: 'en-US', viewport: { width: 1280, height: 800 } })
    // The browser's recogniser needs a microphone and a service, so the page gets one the test can drive.
    await page.addInitScript(() => {
      window.sent = []; window.recognisers = []
      window.SpeechRecognition = window.webkitSpeechRecognition = class {
        start() { window.recognisers.push(this) }
        stop() { this.onend() }
        abort() {}
      }
    })
    page.on('pageerror', error => errors.push(error.message))
    page.on('request', request => { assert.ok(!request.url().includes('/transcribe'), 'settings must never send audio') })
    await page.goto(vite.resolvedUrls.local[0])
    page.setDefaultTimeout(15000)
    const service = page.getByLabel('Speech service', { exact:true })
    await service.selectOption('local')
    await page.getByLabel('Local service URL').fill('http://host.docker.internal:8178/inference')
    await page.getByRole('button',{name:'Save',exact:true}).click()
    await page.getByRole('status').filter({hasText:'Saved'}).waitFor()
    await page.getByRole('button',{name:'Toggle settings'}).click(); await page.getByRole('button',{name:'Toggle settings'}).click()
    await service.waitFor(); assert.equal(await service.inputValue(),'local')
    await page.reload(); await service.waitFor(); assert.equal(await service.inputValue(),'local')
    await service.selectOption('outside')
    await page.getByText('Audio goes through the Host to OpenAI. Your key stays on the Host.',{exact:true}).waitFor()
    await page.getByLabel('API key',{exact:true}).fill('qa-not-a-real-key')
    await page.getByRole('button',{name:'Save',exact:true}).click()
    await page.getByRole('status').filter({hasText:'Saved'}).waitFor()
    await page.reload(); await service.waitFor(); assert.equal(await service.inputValue(),'outside')
    assert.equal(await page.getByLabel('API key',{exact:true}).inputValue(),'')
    assert.equal(await page.getByLabel('API key',{exact:true}).getAttribute('placeholder'),'API key saved')
    assert.match(await fs.readFile(path.join(work,'speech.json'),'utf8'),/qa-not-a-real-key/)
    await service.selectOption('local'); await page.getByLabel('Local service URL').fill('unfinished edit')
    await page.getByRole('button',{name:'Save',exact:true}).click()
    await page.getByRole('status').filter({hasText:'Could not save speech settings.'}).waitFor()
    await service.selectOption('device'); await page.getByRole('button',{name:'Save',exact:true}).click()
    await page.getByRole('status').filter({hasText:'Saved'}).waitFor()
    await page.setViewportSize({width:390,height:844}); await page.reload(); await service.waitFor()
    assert.equal(await service.inputValue(),'device')
    await page.getByText('Audio goes to your device recogniser. Its privacy settings apply.',{exact:true}).waitFor()
    // A call recovers from an error, from a tap before listening starts, and from settings that fail to load.
    await page.getByRole('button',{name:'Call',exact:true}).click()
    const call = page.getByRole('dialog'), idle = call.getByRole('button',{name:'Tap to talk'}), live = call.getByRole('button',{name:'Listening…'})
    const recognisers = count => page.waitForFunction(count => window.recognisers.length === count, count)
    await recognisers(1)
    await page.evaluate(() => window.recognisers[0].onerror({ error:'network' }))
    await idle.click(); await recognisers(2)
    await page.evaluate(() => window.recognisers[1].onresult({ results:[[{transcript:'今天'}],[{transcript:'天气'}]] }))
    await live.click(); await idle.waitFor()
    assert.deepEqual(await page.evaluate(() => window.sent),['今天天气'])
    let release; const held = new Promise(resolve => { release = resolve })
    await page.route('**/v1/speech/settings', async route => { await held; await route.abort().catch(()=>{}) })
    await idle.click(); await live.click(); await idle.waitFor()
    release(); await page.unroute('**/v1/speech/settings')
    await page.route('**/v1/speech/settings', route => route.fulfill({ status:503, body:'speech_unavailable' }))
    await idle.click(); await call.getByText('Voice is not available on this device.').waitFor(); await idle.waitFor()
    await page.unroute('**/v1/speech/settings')
    await idle.click(); await recognisers(3)
    await call.getByRole('button',{name:'End call'}).click(); await call.waitFor({state:'detached'})
    assert.deepEqual(errors,[])
    console.log('PASS speech settings: save, revisit, reload, key redaction, invalid local URL, device recovery, 390px; voice call retries after errors; no audio requests')
  } catch(error) {
    if (page) { const output=path.join(os.tmpdir(),'kami-speech-journey-failure.png'); await page.screenshot({path:output}).catch(()=>{}); console.error('Failure screenshot:',output,'URL:',page.url(),'page errors:',errors) }
    throw error
  } finally {
    await browser?.close(); await vite?.close()
    if(host && host.exitCode===null){host.kill('SIGINT');await once(host,'exit')}
    await fs.rm(work,{recursive:true,force:true})
  }
}
main().catch(error=>{console.error(error);process.exitCode=1})
