import React from 'react';
const {useEffect,useState}=React;
export const app=window.kami;
function assetKey(asset){return app.assets.key(asset)}
function useAsset(asset){
 const key=assetKey(asset),[record,setRecord]=useState(null),[error,setError]=useState(false),[version,setVersion]=useState(0);
 useEffect(()=>{
  let live=true,timer;setRecord(null);setError(false);
  if(!key)return;
  const read=()=>app.assets.get(key).then(value=>{
   if(!live)return;setRecord(value);if(value.status==='processing')timer=setTimeout(read,2000);
  },()=>{if(live)setError(true)});
  read();return()=>{live=false;clearTimeout(timer)};
 },[key,version]);
 return {key,record,error,reload:()=>setVersion(v=>v+1)};
}
export function AppImage({asset,alt='',style,...props}){
 const {key}=useAsset(asset),[thumbnail,setThumbnail]=useState();
 useEffect(()=>{let live=true;setThumbnail(undefined);if(key&&app.assets.preview)app.assets.thumbnail(key).then(url=>{if(live)setThumbnail(url)},()=>{});return()=>{live=false}},[key]);
 if(!key)return null;
 return <img {...props} src={app.assets.preview?thumbnail:app.assets.url(key)} alt={alt} style={{maxWidth:'100%',...style}} onClick={app.assets.preview?undefined:()=>app.assets.open(key)}/>;
}
export function AppVideo({asset,style,...props}){
 const {key,record,error,reload}=useAsset(asset);
 if(!key)return null;
 if(app.assets.preview)return <video poster={app.assets.url(key,'thumbnail')} style={{width:'100%',...style}}/>;
 if(record?.hasPlayback||record?.status==='ready')return <video {...props} src={app.assets.url(key,'playback')} controls playsInline preload="none" style={{maxWidth:'100%',...style}}/>;
 return <div role="status" style={{padding:12,...style}}>
  {app.assets.text(error||record?.status==='failed'?'File unavailable.':'Processing video…')}
  {record?.status==='failed'&&<button onClick={()=>app.assets.retry(key).then(reload)}>{app.assets.text('Retry')}</button>}
  <button onClick={()=>app.assets.download(key)}>{app.assets.text('Download')}</button>
 </div>;
}
export function AppFile({asset,children,...props}){
 const {key,record}=useAsset(asset);
 if(!key)return null;
 return <button {...props} disabled={app.assets.preview} onClick={()=>app.assets.download(key)}>{children||record?.name||app.assets.text('Download')}</button>;
}
