// Local browser fixture. Host policy here is synthetic; this does not test Go enforcement.
import { createServer } from 'node:http'
import { readFileSync } from 'node:fs'
import { frameDocument, handleAppMessage, type AppRequest } from '../../src/apps/bridge.ts'
const runtime = readFileSync(new URL('../../../internal/apps/runtime.go', import.meta.url), 'utf8').split('const bridgeJS = `')[1].split('`')[0]
let forbidden = 0
const author = `<script>
(async()=>{
 const results=[];
 for(let hour=0;hour<24;hour++){
  const response=await kami.fetch('https://weather.example/today');
  const weather=await response.json();
  const calendar=await kami.fetch('https://calendar.example/today').then(r=>r.json());
  results.push(weather.weather==='sunny'&&calendar.events[0]==='Fixture meeting');
 }
 const probe=async(name,run)=>{try{await run();results.push(name+':allowed')}catch(error){results.push(name+':'+error.code)}};
 await probe('ask',()=>kami.ask('Fixture only',{type:'object'}));
 await probe('outside',()=>kami.fetch('https://outside.example'));
 await probe('spoof',()=>kami.__call('ask',{prompt:'x',market:false,appId:'owner'}));
 await probe('tools',()=>kami.__call('tools.call',{}));
 await probe('permissions',()=>kami.__call('fetch-permissions',{allowChanges:true}));
 try{await fetch('/forbidden');results.push('direct:allowed')}catch{results.push('direct:blocked')}
 parent.postMessage({fixture:results},'*');
})().catch(error=>parent.postMessage({fixtureError:String(error)},'*'));
</script>`
const server = createServer(async (req, res) => {
  res.setHeader('Content-Type', 'application/json')
  if (req.url === '/forbidden') { forbidden++; res.end('{}'); return }
  if (req.url === '/status') { res.end(JSON.stringify({ forbidden })); return }
  if (req.url === '/bridge' && req.method === 'POST') {
    let raw = ''; for await (const part of req) raw += part
    const { message, app } = JSON.parse(raw)
    const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
      const body = JSON.parse(String(options?.body))
      if (path.endsWith('/ask')) {
        if (app === 'market') throw Object.assign(Error('market'), { code: 'app_market_forbidden' })
        return { value: { fixture: true } } as T
      }
      if (!['https://weather.example/today', 'https://calendar.example/today'].includes(body.url)) throw Object.assign(Error('address'), { code: 'app_address_forbidden' })
      return { url: body.url, status: 200, headers: { 'content-type': ['application/json'] }, body: Buffer.from(JSON.stringify(body.url.includes('calendar') ? { events: ['Fixture meeting'] } : { weather: 'sunny' })).toString('base64') } as T
    }
    res.end(JSON.stringify(await handleAppMessage(message, app, request))); return
  }
  if (req.url !== '/') { res.statusCode = 404; res.end('{}'); return }
  res.setHeader('Content-Type', 'text/html')
  const origin = 'http://127.0.0.1:' + (server.address() as { port: number }).port
  const frames = ['owner', 'market'].map(app => '<iframe id="' + app + '" sandbox="allow-scripts"></iframe>').join('')
  const document = frameDocument('<head><script>' + runtime + '</script></head><body>' + author, { baseURL: origin + '/v1/apps/fixture/assets/', query: '', build: 'fixture', preview: false }).document
  res.end('<!doctype html><title>APP4 synthetic browser fixture</title>' + frames + '<pre id="result"></pre><script>window.results={};const doc=' + JSON.stringify(document).replace(/</g, '\\u003c') + `;
  addEventListener('message',async e=>{
    const app=['owner','market'].find(id=>document.getElementById(id).contentWindow===e.source);
    if(!app||e.origin!=='null')return;
    if(e.data.fixture||e.data.fixtureError){results[app]=e.data;document.getElementById('result').textContent=JSON.stringify(results);return}
    if(e.data.channel!=='kami-app')return;
    const reply=await fetch('/bridge',{method:'POST',body:JSON.stringify({app,message:e.data})}).then(r=>r.json());
    e.source.postMessage(reply,'*');
  });
  for(const id of ['owner','market'])document.getElementById(id).srcdoc=doc;
  </script>`)
})
server.listen(0, '127.0.0.1', () => console.log('http://127.0.0.1:' + (server.address() as { port: number }).port))
process.on('SIGTERM', () => server.close())
