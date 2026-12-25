package apps

import _ "embed"

//go:embed media_runtime.js
var mediaRuntime string

// The client tells the page about data saved elsewhere, so nothing here polls.
const bridgeJS = `(()=>{
const pending=new Map(),watching=new Set();
let dataRevision=0;
const newId=()=>{const b=crypto.getRandomValues(new Uint8Array(16));b[6]=(b[6]&15)|64;b[8]=(b[8]&63)|128;const h=[...b].map(v=>v.toString(16).padStart(2,'0')).join('');return h.slice(0,8)+'-'+h.slice(8,12)+'-'+h.slice(12,16)+'-'+h.slice(16,20)+'-'+h.slice(20)};
const receive=e=>{const m=e.data;if(window.parent!==window&&e.source!==window.parent)return;if(!m)return;if(m.channel==='kami-app-changed'){for(const tell of [...watching])try{tell(m.value)}catch(error){setTimeout(()=>{throw error})}return}if(m.channel!=='kami-app-result')return;const p=pending.get(m.id);if(!p)return;pending.delete(m.id);clearTimeout(p.timer);m.error?p.reject(Object.assign(new Error(m.error),{code:m.code})):p.resolve(m.value)};
window.addEventListener('message',receive);
window.kamiReceive=m=>receive({data:m,source:window.parent});
function call(method,args,timeout=20000){return new Promise((resolve,reject)=>{const id=newId();const timer=setTimeout(()=>{pending.delete(id);reject(new Error('App request timed out'))},timeout);pending.set(id,{resolve,reject,timer});const m={channel:'kami-app',id,method,args};if(window.ReactNativeWebView)window.ReactNativeWebView.postMessage(JSON.stringify(m));else window.parent.postMessage(m,'*')})}
window.kami={
 __call:call,
 newId,
 data:{read:async()=>{const d=await call('data.read',{});dataRevision=d.revision??0;return d},write:async value=>{const d=await call('data.write',{value,revision:dataRevision});dataRevision=d.revision??dataRevision;return d}},
 subscribe:listener=>{let live=true,told=false;const tell=state=>{told=true;listener(state)};watching.add(tell);call('state.read',{}).then(state=>{if(live&&!told)tell(state)},()=>{});return()=>{live=false;watching.delete(tell)}}
};
})();`
