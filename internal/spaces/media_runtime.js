;(()=>{
const space=window.kamiSpace, config=window.__kamiSpaceMedia||{};
const labels=config.labels||{}, text=(key)=>labels[key]||key;
const keyOf=ref=>{
 let value=typeof ref==='string'?ref:ref?.assetId;
 if(!value)return '';
 const match=/\/assets\/([0-9a-f-]{36})\/content/.exec(value);
 return match?match[1]:value;
};
const url=(ref,variant='original')=>{
 const id=keyOf(ref);if(!/^[0-9a-f-]{36}$/.test(id)||!config.baseURL)return '';
 return config.baseURL+id+'/content?'+(config.query?config.query+'&':'')+'variant='+variant;
};
let running=0;const queue=[];
const queued=task=>new Promise((resolve,reject)=>{queue.push({task,resolve,reject});pump()});
function pump(){while(running<4&&queue.length){running++;const job=queue.shift();job.task().then(job.resolve,job.reject).finally(()=>{running--;pump()})}}
const thumbnails=new Map();
space.assets={
 preview:!!config.preview,
 url, key:keyOf,text,
 get:ref=>queued(()=>space.__call('assets.get',{assetId:keyOf(ref)})),
 retry:ref=>space.__call('assets.retry',{assetId:keyOf(ref)}),
 thumbnail:ref=>{
  const id=keyOf(ref);if(!thumbnails.has(id)){
   const promise=(async()=>{
    for(let attempt=0;attempt<450;attempt++){
      const value=await queued(()=>space.__call('assets.thumbnail',{assetId:id}));
      if(value.url)return value.url;
      if(!value.processing)throw Error(text('File unavailable.'));
      await new Promise(resolve=>setTimeout(resolve,2000));
    }
    throw Error(text('File unavailable.'));
   })();
   thumbnails.set(id,promise);promise.catch(()=>thumbnails.delete(id));
  }
  return thumbnails.get(id);
 },
 pick:({kind='file'}={})=>{
  if(config.preview)return Promise.reject(Object.assign(new Error(text('Read-only preview')),{code:'read_only'}));
  // Ancestor user activation is still live when the immediate Bridge message
  // reaches the host; never await networking before opening its picker.
  return space.__call('assets.pick',{kind},900000);
 },
 open:ref=>{document.querySelectorAll('video,audio').forEach(node=>node.pause());return space.__call('assets.open',{assetId:keyOf(ref)})},
 download:ref=>space.__call('assets.download',{assetId:keyOf(ref)})
};
document.addEventListener('play',event=>{
 const active=event.target;
 if(config.preview){active.pause();return}
 document.querySelectorAll('video,audio').forEach(node=>{if(node!==active)node.pause()});
},true);
const pause=()=>document.querySelectorAll('video,audio').forEach(node=>node.pause());
document.addEventListener('visibilitychange',()=>{if(document.hidden)pause()});
window.addEventListener('pagehide',pause);
window.addEventListener('message',event=>{if(event.source===window.parent&&event.data?.channel==='kami-space-pause')pause()});
})();
