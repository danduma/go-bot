import { environmentScript, shellSDKScript, type AppEnvironment } from './shell.ts'
/** Added to the records runtime by both document adapters, before author scripts. */
// Not every browser has Request.body, so the script reads the bytes instead.
export const liveSDKScript = `(()=>{
const kami=window.kami;
if(!kami||kami.fetch)return;
const encode=buffer=>{let text='';for(const byte of new Uint8Array(buffer))text+=String.fromCharCode(byte);return btoa(text)};
const decode=body=>Uint8Array.from(atob(body||''),c=>c.charCodeAt(0));
kami.fetch=async(input,options={})=>{
 const {key,...init}=options;
 const request=new Request(input,init),headers={};
 request.headers.forEach((value,name)=>{headers[name]=[value]});
 const body=['GET','HEAD'].includes(request.method)?undefined:encode(await request.arrayBuffer())||undefined;
 const result=await kami.__call('fetch',{url:request.url,method:request.method,headers,body,key},300000);
 if(result.pending)return {pending:true,approval:result.approval};
 const response=new Response([101,204,205,304].includes(result.status)||request.method==='HEAD'?null:decode(result.body),{status:result.status,headers:Object.entries(result.headers||{}).flatMap(([name,values])=>values.map(value=>[name,value]))});
 Object.defineProperty(response,'url',{value:result.url});
 return response;
};
kami.ask=async(prompt,schema)=>{const result=await kami.__call('ask',{prompt,schema},300000);return result.value};
let line;
kami.tile={set:async text=>{
 text=String(text??'');
 if(text===line)return;
 line=text;
 try{await kami.__call('tile.set',{text})}catch(error){if(line===text)line=undefined;throw error}
}};
})();`

export function liveDocument(html: string, environment?: AppEnvironment) {
  // The Host's first script creates kami. Extend it before any author code runs.
  return html.replace(/(<head[^>]*>\s*<script>)([\s\S]*?)(<\/script>)/i,
    (_, open: string, runtime: string, close: string) => open + runtime + '\n' + liveSDKScript + '\n' + (environment ? environmentScript(environment) : '') + shellSDKScript + close)
}
