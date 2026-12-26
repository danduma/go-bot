// Actual web and mobile ConnectCard + flow hooks and transports. Native visual
// primitives use DOM adapters; no emulator or Google account is needed.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src', mobile = root + '/mobile/src'
const diagnostic = 'enable gmail.googleapis.com in the selected Google project'
const httpDiagnostic = 'Google setup check returned HTTP 403; check the project, Cloud token and Resource Manager/Service Usage permissions'

const existingJSON = JSON.stringify({installed:{project_id:'synthetic-project',client_id:'123-synthetic.apps.googleusercontent.com',client_secret:'synthetic-secret'}})

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-connect-errors-'))
  let browser, server
  const errors = [], requests = []
  const attempt = { id: 'attempt-1', key: 'connector/google', method: 'browser', status: 'running', prompts: [], notices: [], createdAt: 1, updatedAt: 1 }
  const adapters = {
    native: `import React from 'react'; export const View=({children})=><div>{children}</div>; export const Pressable=({children,onPress,accessibilityRole,accessibilityState})=><button role={accessibilityRole} aria-selected={accessibilityState?.selected} onClick={onPress}>{children}</button>; export const StyleSheet={create:x=>x,hairlineWidth:1}; export const Text=({children})=><span>{children}</span>; export const Switch=()=>{throw Error('Unexpected confirmation')}; export const Linking={openURL:()=>{throw Error('Unexpected external link')}};`,
    ui: `import React from 'react'; export const s={}; export const Hint=({children})=>children?<p role="alert">{children}</p>:null; export const Button=({label,onPress,disabled,busy})=><button disabled={disabled||busy} onClick={onPress}>{label}</button>; export const Field=({label,value,onChangeText,secureTextEntry})=><label>{label}<input type={secureTextEntry?'password':'text'} value={value} onChange={e=>onChangeText(e.target.value)}/></label>; export const Sheet=({title,children})=><div role="dialog" aria-label={title}>{children}</div>; export const SheetScroll=({children})=><div>{children}</div>; export const accent='#000',ink='#000',muted='#000';`,
    frame: `import React from 'react'; export const CardFrame=({title,children,note})=><section role="region" aria-label={title}><p>{note}</p>{children}</section>;`,
    auth: `export const AuthorizationProgress=()=><span>Sign-in progress</span>; export const MCPDetails=()=>{throw Error('Unexpected authorization')};`,
    files: `export const Paths={document:'synthetic'}; export class File {constructor(uri){this.uri=uri} exists=true; size=1; delete(){window.deletedCopies=(window.deletedCopies||0)+1} text(){if(this.uri==='picked')return Promise.resolve(window.pickedJSON); return Promise.resolve(localStorage.getItem('native-language')||'')} create(){} write(value){localStorage.setItem('native-language',value)}}`,
    picker: `export const getDocumentAsync=async()=>window.pickedJSON?{canceled:false,assets:[{uri:'picked',name:'client_secret.json'}]}:{canceled:true,assets:null};`,
    device: `export const getLocales=()=>navigator.languages.map(languageTag=>({languageTag}));`,
  }
  try {
    for (const [name, code] of Object.entries(adapters)) await fs.writeFile(`${work}/${name}.tsx`, code)
    await fs.writeFile(work + '/index.html', '<html><head><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react'; import {createRoot} from 'react-dom/client';
import {LocaleProvider, useLocale} from '${src}/locale.tsx';
import {LocaleProvider as MobileLocaleProvider, useLocale as useMobileLocale} from '${mobile}/locale.tsx';
import {CardContext} from '${src}/chat/cards/useCards.ts'; import {webCardCalls} from '${src}/chat/cards/webCalls.ts';
import {TranscriptCache} from '${src}/chat/transcriptCache.ts'; import {mobileConnectChat} from '${mobile}/connections/calls.ts';
import {ConnectCard} from '${src}/connections/ConnectCard.tsx'; import {ConnectCard as MobileCard} from '${mobile}/connections/ConnectCard.tsx';
const native=location.search.includes('mobile'), calls=webCardCalls('synthetic-owner',new TranscriptCache(),'saved-chat');
if(native) calls.connectChat=mobileConnectChat({request:async(path,options)=>{const res=await fetch(path,{...options,headers:{...options?.headers,'X-User-Id':'synthetic-owner'}}); if(!res.ok) throw Error('Setup rejected'); return res.json()}},'saved-chat');
function Language(){const web=useLocale(), phone=useMobileLocale(); const locale=native?phone:web;return <select aria-label="Test language" value={locale.language} onChange={e=>native?phone.changeLanguage(e.target.value):web.setLanguage(e.target.value)}>{['en','zh-CN','zh-TW','es','ja','pt-BR','fr','de','ko'].map(l=><option key={l}>{l}</option>)}</select>}
const Card=native?MobileCard:ConnectCard;
createRoot(document.getElementById('root')).render(<LocaleProvider><MobileLocaleProvider><Language/><CardContext.Provider value={{calls,active:true,busy:false,replies:new Map(),send:()=>{throw Error('Unexpected message')},openConnections:()=>{throw Error('Unexpected Settings')}}}><Card callId="saved-call" card={{component:'Connect',text:'Connect Google',service:'google'}}/></CardContext.Provider></MobileLocaleProvider></LocaleProvider>);`)
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    const alias = { 'react-dom': modules + '/react-dom', react: modules + '/react', 'lucide-react-native': modules + '/lucide-react', 'react-native': work + '/native.tsx', 'expo-file-system': work + '/files.tsx', 'expo-localization': work + '/device.tsx', 'expo-document-picker': work + '/picker.tsx' }
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias }, plugins: [{name:'native-visual-adapters',enforce:'pre',resolveId(id, importer){
      if (!importer?.startsWith(mobile)) return
      if (id === '../ui') return work + '/ui.tsx'
      if (id === '../cards/CardView') return work + '/frame.tsx'
      if (id === '../extensions/Authorizations') return work + '/auth.tsx'
    }}], build: { outDir: work + '/dist', minify: false } })
    const stateFile = work + '/saved-flow.json'
    const initial = {service:'google',status:'setup',step:'project',fields:[{id:'desktopJSON',label:'Downloaded Desktop client JSON',secret:true,optional:true},{id:'projectId',label:'Google Cloud project ID'},{id:'cloudAccessToken',label:'Temporary Cloud access token',secret:true}]}
    server = http.createServer(async (req, res) => {
      try {
        const at = new URL(req.url, 'http://localhost').pathname
        if (!at.startsWith('/v1/')) {
          const file = at === '/' ? '/index.html' : at
          res.writeHead(200, {'Content-Type': file.endsWith('.js')?'text/javascript':'text/html'}).end(await fs.readFile(work+'/dist'+file)); return
        }
        assert.equal(req.headers['x-user-id'],'synthetic-owner')
        let value
        if(at === '/v1/connectors/chat/saved-chat/saved-call/check') {
          let raw=''; for await (const chunk of req) raw+=chunk
          const body=JSON.parse(raw); assert.equal(body.step,'project'); assert.equal(req.method,'POST'); requests.push(body)
          const flow=JSON.parse(await fs.readFile(stateFile,'utf8'))
          if(body.values.desktopJSON) {
            const next={service:'google',status:'signin',connectionId:'google',method:'app'}
            await fs.writeFile(stateFile,JSON.stringify(next))
            res.writeHead(200,{'Content-Type':'application/json'}).end(JSON.stringify(next)); return
          }
          flow.error=diagnostic
          await fs.writeFile(stateFile,JSON.stringify(flow))
          res.writeHead(400,{'Content-Type':'application/json'}).end(JSON.stringify({error:'invalid_connection_request',message:diagnostic})); return
        } else if(at === '/v1/connectors/chat/saved-chat/saved-call') value=JSON.parse(await fs.readFile(stateFile,'utf8'))
        else if(at === '/v1/host/extensions/authorization') value=req.method==='GET'?[]:attempt
        else if(at === '/v1/host/extensions/authorization/attempt-1') value=attempt
        else if(at === '/v1/host/mcp') value={status:{servers:[]}}
        else throw Error('Unexpected endpoint '+at)
        res.writeHead(200,{'Content-Type':'application/json'}).end(JSON.stringify(value))
      } catch(error){ errors.push(String(error));res.writeHead(500).end('{}') }
    })
    await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
    browser=await chromium.launch({headless:true,...(process.env.CHROME_PATH&&{executablePath:process.env.CHROME_PATH})})
    // Load expected text through Node's type stripping, independently of the UI bundle.
    const {connectSetupError}=await import(pathToFileURL(src+'/connections/setupErrors.ts'))
    const {connectSetupText,setupNotes}=await import(pathToFileURL(src+'/connections/setupText.ts'))
    for(const native of [false,true]) {
      await fs.writeFile(stateFile,JSON.stringify(initial))
      const page=await browser.newPage({locale:'ja-JP'}); page.setDefaultTimeout(8000)
      page.on('pageerror',error=>errors.push(String(error)))
      const origin=`http://127.0.0.1:${server.address().port}`
      await page.route('**/*',route=>route.request().url().startsWith(origin+'/')?route.continue():route.abort())
      await page.goto(origin+(native?'/?mobile':'/'))
      const card=page.getByRole('region',{name:/Gmail/})
      await page.getByRole('combobox').selectOption('ja')
      const tab=(language,name)=>card.getByRole('tab',{name:connectSetupText(language,name),exact:true})
      const field=(language,name)=>card.getByLabel(connectSetupText(language,name),{exact:true})
      await tab('ja','Create new').click()
      await field('ja','Google Cloud project ID').fill('synthetic-project')
      await field('ja','Temporary Cloud access token').fill('synthetic-token')
      await card.getByRole('button',{name:'この手順を確認',exact:true}).click()
      await card.getByRole('alert').filter({hasText:connectSetupError('ja',diagnostic)}).waitFor()
      assert.equal(await field('ja','Google Cloud project ID').inputValue(),'synthetic-project')
      // Reload reads the saved Host error and the persisted language preference.
      await page.reload()
      await card.getByRole('alert').filter({hasText:connectSetupError('ja',diagnostic)}).waitFor()
      assert.equal(await field('ja','Temporary Cloud access token').inputValue(),'')
      for(const language of ['en','zh-CN','zh-TW','es','ja','pt-BR','fr','de','ko']) {
        await page.getByRole('combobox').selectOption(language)
        await card.getByRole('alert').filter({hasText:connectSetupError(language,diagnostic)}).waitFor()
        await card.getByText(connectSetupText(language,setupNotes.project),{exact:true}).waitFor()
        await tab(language,'Have credentials').click()
        await card.getByText(connectSetupText(language,setupNotes.existing),{exact:true}).waitFor()
        await tab(language,'Create new').click()
      }
      await fs.writeFile(stateFile,JSON.stringify({...initial,error:httpDiagnostic}))
      await page.reload()
      await card.getByRole('alert').filter({hasText:connectSetupError('ko',httpDiagnostic)}).waitFor()
      // An existing client needs its JSON alone, also after typing part of the guided step.
      await fs.writeFile(stateFile,JSON.stringify(initial))
      await page.reload()
      await page.getByRole('combobox').selectOption('en')
      const choose=card.getByRole('button',{name:'Choose JSON file',exact:true})
      await tab('en','Create new').click()
      await field('en','Temporary Cloud access token').fill('synthetic-token')
      await tab('en','Have credentials').click()
      assert.equal(await card.getByRole('textbox').count(),0)
      const pick=async text=>{
        if(native) { await page.evaluate(value=>{window.pickedJSON=value},text); await choose.click() }
        else await card.locator('input[type=file]').setInputFiles({name:'client_secret.json',mimeType:'application/json',buffer:Buffer.from(text)})
      }
      if(native) { await choose.click(); assert.equal(await choose.isEnabled(),true,'closing the picker changes nothing') }
      await pick('not JSON')
      await card.getByText('Select a valid JSON configuration file.',{exact:true}).waitFor()
      await pick(existingJSON)
      await card.getByText('Finish signing in with Google to go on.').waitFor()
      await page.getByRole('dialog').waitFor()
      assert.deepEqual(requests.at(-1),{step:'project',values:{desktopJSON:existingJSON}})
      assert.equal(await choose.count(),0)
      if(native) assert.equal(await page.evaluate(()=>window.deletedCopies),2,'no copy of the secret stays behind')
      await page.close()
    }
    assert.equal(requests.length,4); assert.deepEqual(errors,[])
    console.log('Web and mobile ConnectCard: rejected check, nine locales, saved errors, reload, HTTP details and existing Desktop JSON passed')
  } finally {
    await browser?.close()
    if(server){server.closeAllConnections();await new Promise(resolve=>server.close(resolve))}
    await fs.rm(work,{recursive:true,force:true})
  }
}
main().catch(error=>{console.error(error);process.exitCode=1})
