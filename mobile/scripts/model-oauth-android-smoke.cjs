const assert = require('node:assert/strict')
const http = require('node:http')
const {execFileSync} = require('node:child_process')
const fs = require('node:fs'), path = require('node:path')
const serial=process.env.OAUTH_ANDROID_SERIAL||'emulator-5580', root=path.resolve(__dirname,'../..'), out=path.join(root,'test-results/model-oauth')
const adbPath=path.join(process.env.HOME,'Library/Android/sdk/platform-tools/adb')
const adb=(...args)=>execFileSync(adbPath,['-s',serial,...args],{encoding:'utf8',timeout:30000})
const wait=ms=>new Promise(resolve=>setTimeout(resolve,ms))
function nodes(){
 const dump=adb('shell','uiautomator','dump','/sdcard/oauth-ui.xml')
 if(!dump.includes('UI hierchary dumped to:'))return []
 const xml=adb('shell','cat','/sdcard/oauth-ui.xml');fs.writeFileSync(path.join(out,'android-ui.xml'),xml)
 return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag])=>Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m=>[m[1],m[2].replace(/&amp;/g,'&').replace(/&quot;/g,'"')])))
}
const rect=node=>node.bounds.match(/\d+/g).map(Number)
function press(node){const b=rect(node);adb('shell','input','tap',String((b[0]+b[2])>>1),String((b[1]+b[3])>>1))}
async function find(labels,timeout=30000){
 const end=Date.now()+timeout
 while(Date.now()<end){
  const all=nodes()
  if(all.some(n=>n.text==="System UI isn't responding")){const button=all.find(n=>n.text==='Wait');if(button){press(button);await wait(1000);continue}}
  const permission=all.find(n=>n['resource-id']?.includes('permission_allow_button'))
  if(permission){press(permission);continue}
  const matches=all.filter(n=>(labels.includes(n.text)||labels.includes(n['content-desc'])||labels.some(label=>n['content-desc']?.startsWith(label+', ')))&&rect(n)[3]-rect(n)[1]>30&&rect(n)[2]>rect(n)[0])
  if(matches.length)return matches.find(n=>n.clickable==='true')||matches[0]
  adb('shell','input','swipe','540','1850','540','750','250');await wait(400)
 }
 throw Error('Native control not found: '+labels.join(' / '))
}
async function tap(...labels){press(await find(labels));await wait(400)}
function screenshot(name){fs.writeFileSync(path.join(out,name+'.png'),execFileSync(adbPath,['-s',serial,'exec-out','screencap','-p']))}

const origin='http://127.0.0.1:8096'
async function callback(){
 const entries=await fetch(origin+'/v1/settings/models/authorization').then(r=>r.json()),entry=entries.find(e=>e.inFlight)
 assert.ok(entry,'real Host authorization is running')
 const attempt=await fetch(origin+'/v1/settings/models/authorization/'+entry.attemptId).then(r=>r.json()),config=attempt.prompts[0].loopback,login=new URL(config.authorizationUrl),target=new URL(config.redirectUri)
 const code=Buffer.from(JSON.stringify({Nonce:login.searchParams.get('nonce'),Challenge:login.searchParams.get('code_challenge')})).toString('base64url')
 target.search=new URLSearchParams({state:config.state,code,client_id:'oaiapp_android'}).toString()
 const port=adb('forward','tcp:0','tcp:'+target.port).trim()
 try{const status=await new Promise((resolve,reject)=>http.get({hostname:'127.0.0.1',port:Number(port),path:target.pathname+target.search,headers:{Host:target.host}},reply=>{reply.resume();reply.on('end',()=>resolve(reply.statusCode))}).on('error',reject));assert.equal(status,200)}finally{adb('forward','--remove','tcp:'+port)}
}
async function prepareBrowser(){
 for(let i=0;i<6;i++){const all=nodes(),control=all.find(n=>['Stay signed out','Use without an account','Not now','No thanks','Got it','Keep Google'].includes(n.text));if(!control)break;press(control);await wait(600)}
}
async function run(){
 fs.mkdirSync(out,{recursive:true});assert.ok(serial.startsWith('emulator-'),'dedicated QA emulator required')
 adb('shell','pm','clear','com.kami.mobile');adb('shell','am','start','-n','com.kami.mobile/.MainActivity')
 await find(['Connect','连接']);const fields=nodes().filter(n=>n.class==='android.widget.EditText');assert.equal(fields.length,2)
 press(fields[0]);adb('shell','input','text','http://10.0.2.2:8096');press(fields[1]);adb('shell','input','text','model-oauth-android');adb('shell','input','keyevent','4');await tap('Connect','连接')
 await tap('Me','我的');await tap('Settings','设置');await tap('Models','模型')
 await tap('Use your ChatGPT plan','使用 ChatGPT 套餐');await tap('Continue with ChatGPT','使用 ChatGPT 继续');await tap('Continue in browser','在浏览器中继续')
 await wait(900);await prepareBrowser();await callback();await find(['Authorization is ready.','授权已就绪。'])
 screenshot('android-authorized');await tap('Done','完成')
 // Return toward the card header after closing the inline authorization view.
 adb('shell','input','swipe','540','750','540','1850','250');await wait(400)
 await tap('Choose a ChatGPT model','选择 ChatGPT 模型');await tap('Balanced')
 await find(['qa-balanced']);screenshot('android-model-selected')
 const settings=await fetch(origin+'/v1/settings/models').then(r=>r.json());assert.ok(Object.values(settings.endpoints).some(e=>e.models.includes('qa-balanced')&&e.connectionStatus==='connected'))
 console.log('Android native model settings → Custom Tabs → native loopback → real Go Host JWT exchange → model selection passed.')
}
run().catch(error=>{try{screenshot('android-error')}catch{};console.error(error);process.exitCode=1})
