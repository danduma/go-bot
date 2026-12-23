import React, {useEffect,useState} from 'react'
import {space,SpaceImage,SpaceFile,SpaceVideo} from '@kami/spaces'
import cover from './assets/cover.png'
import clip from './assets/clip.mp4'
import notice from './assets/notice.txt'
export default function App(){
 const [data,setData]=useState<any>({}),[draft,setDraft]=useState<any>(),[error,setError]=useState('')
 useEffect(()=>{space.data.read().then(v=>setData(v.value))},[])
 async function save(next:any){
  setDraft(next)
  try{await space.data.write(next);setData(next);setDraft(undefined);setError('')}catch{setError('Save failed')}
 }
 async function upload(kind:string){try{const file=await space.assets.pick({kind});if(file)await save({...data,[kind]:file})}catch(e){setError(String(e)+" code="+(e as any).code)}}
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
  {data.image&&<SpaceImage asset={data.image} alt="Uploaded photo"/>}
  {data.file&&<SpaceFile asset={data.file}/>}
  {data.video&&<SpaceVideo asset={data.video} aria-label="Uploaded video"/>}
 </main>
}
