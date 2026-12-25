import React, {useEffect,useState} from 'react'
import {app,AppImage,AppFile,AppVideo,type AssetReference} from '@kami/apps'
import cover from './assets/cover.png'
import clip from './assets/clip.mp4'
import notice from './assets/notice.txt'
type Media = {image?:AssetReference;file?:AssetReference;video?:AssetReference}
const gallery=app.records.collection<Media>('gallery')
export default function App(){
 const [data,setData]=useState<Media>({}),[draft,setDraft]=useState<Media>(),[error,setError]=useState('')
 useEffect(()=>gallery.watch({},rows=>setData(rows.find(row=>row.id==='media')?.value??{}),()=>setError('Could not load data')),[])
 async function save(next:Media){
  setDraft(next)
  try{const saved=await gallery.put(next,'media');setData(saved.value);setDraft(undefined);setError('')}catch{setError('Save failed')}
 }
 async function upload(kind:'image'|'file'|'video'){try{const file=await app.assets.pick({kind});if(file)await save({[kind]:file})}catch(e){setError(String(e)+" code="+(e as any).code)}}
 return <main style={{padding:20}}>
  <h1>Family gallery</h1>
  <div className="media-background" aria-label="CSS cover"/>
  <img src={cover} alt="Cover" style={{width:'100%',height:140,objectFit:'cover'}}/>
  <video src={clip} preload="none" controls playsInline style={{width:'100%'}}/>
  <button onClick={()=>upload('image')}>Upload photo</button>
  <button onClick={()=>upload('file')}>Upload document</button>
  <button onClick={()=>upload('video')}>Upload video</button>
  <a href={notice} download="notice.txt" onClick={async e=>{e.preventDefault();const response=await fetch(notice);const url=URL.createObjectURL(await response.blob());const link=document.createElement('a');link.href=url;link.download='notice.txt';document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(url),1000)}}>Download notice</a>
  {error&&<p role="alert">{error}</p>}
  {draft&&<button onClick={()=>save(draft)}>Retry save</button>}
  {data.image&&<AppImage asset={data.image} alt="Uploaded photo"/>}
  {data.file&&<AppFile asset={data.file}/>}
  {data.video&&<AppVideo asset={data.video} aria-label="Uploaded video"/>}
 </main>
}
