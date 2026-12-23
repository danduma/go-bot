import React from 'react';
const {useEffect,useState}=React;
export const space=window.kamiSpace;
function assetKey(asset){return space.assets.key(asset)}
function useAsset(asset){
 const key=assetKey(asset),[record,setRecord]=useState(null),[error,setError]=useState(false),[version,setVersion]=useState(0);
 useEffect(()=>{
  let live=true,timer;setRecord(null);setError(false);
  if(!key)return;
  const read=()=>space.assets.get(key).then(value=>{
   if(!live)return;setRecord(value);if(value.status==='processing')timer=setTimeout(read,2000);
  },()=>{if(live)setError(true)});
  read();return()=>{live=false;clearTimeout(timer)};
 },[key,version]);
 return {key,record,error,reload:()=>setVersion(v=>v+1)};
}
export function SpaceImage({asset,alt='',style,...props}){
 const {key}=useAsset(asset),[thumbnail,setThumbnail]=useState();
 useEffect(()=>{let live=true;setThumbnail(undefined);if(key&&space.assets.preview)space.assets.thumbnail(key).then(url=>{if(live)setThumbnail(url)},()=>{});return()=>{live=false}},[key]);
 if(!key)return null;
 return <img {...props} src={space.assets.preview?thumbnail:space.assets.url(key)} alt={alt} style={{maxWidth:'100%',...style}} onClick={space.assets.preview?undefined:()=>space.assets.open(key)}/>;
}
export function SpaceVideo({asset,style,...props}){
 const {key,record,error,reload}=useAsset(asset);
 if(!key)return null;
 if(space.assets.preview)return <video poster={space.assets.url(key,'thumbnail')} style={{width:'100%',...style}}/>;
 if(record?.hasPlayback||record?.status==='ready')return <video {...props} src={space.assets.url(key,'playback')} controls playsInline preload="none" style={{maxWidth:'100%',...style}}/>;
 return <div role="status" style={{padding:12,...style}}>
  {space.assets.text(error||record?.status==='failed'?'File unavailable.':'Processing video…')}
  {record?.status==='failed'&&<button onClick={()=>space.assets.retry(key).then(reload)}>{space.assets.text('Retry')}</button>}
  <button onClick={()=>space.assets.download(key)}>{space.assets.text('Download')}</button>
 </div>;
}
export function SpaceFile({asset,children,...props}){
 const {key,record}=useAsset(asset);
 if(!key)return null;
 return <button {...props} disabled={space.assets.preview} onClick={()=>space.assets.download(key)}>{children||record?.name||space.assets.text('Download')}</button>;
}
