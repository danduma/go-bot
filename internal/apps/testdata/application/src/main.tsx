import React, {useEffect, useRef, useState} from 'react'
import {createRoot} from 'react-dom/client'
import * as THREE from 'three'
import {OrbitControls} from 'three/addons/controls/OrbitControls.js'
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js'
import {app, AppImage, type AssetReference} from '@kami/apps'
import './style.css'

type Settings = {count?:number;image?:AssetReference}
const settings=app.records.collection<Settings>('settings')
function App() {
 const scene = useRef<HTMLDivElement>(null), [status,setStatus]=useState('Loading scene'),[data,setData]=useState<Settings>({}),[error,setError]=useState('')
 useEffect(()=>settings.watch({},rows=>setData(rows.find(row=>row.id==='main')?.value??{}),()=>setError('Could not load data')),[])
 useEffect(()=>{
  const host=scene.current!; let disposed=false
  const renderer = new THREE.WebGLRenderer({antialias:true,preserveDrawingBuffer:true})
  renderer.setPixelRatio(Math.min(devicePixelRatio,2));renderer.setClearColor('#cce8f2');renderer.domElement.setAttribute('aria-label','3D scene');host.append(renderer.domElement)
  const world=new THREE.Scene(),camera=new THREE.PerspectiveCamera(45,1,.1,100);camera.position.set(2,2,4)
  const controls=new OrbitControls(camera,renderer.domElement);controls.target.set(0,.3,0);controls.update()
  const resize=()=>{const w=host.clientWidth,h=host.clientHeight;renderer.setSize(w,h);camera.aspect=w/h;camera.updateProjectionMatrix()}
  const observer=new ResizeObserver(resize);observer.observe(host);resize()
  let count=0;renderer.setAnimationLoop(()=>{if(!document.hidden){renderer.render(world,camera);renderer.domElement.dataset.frames=String(++count)}})
  const texture=new THREE.TextureLoader().load(new URL('./media/cover.png',document.baseURI).href)
  const mesh=new THREE.Mesh(new THREE.BoxGeometry(.8,.8,.8),new THREE.MeshBasicMaterial({map:texture,color:'#e64e4e'}));mesh.position.set(.7,.4,0);world.add(mesh)
  Promise.all([
   new GLTFLoader().loadAsync(new URL('./geometry/scene.gltf',document.baseURI).href),
   import('./feature'),
   new Promise<void>((resolve,reject)=>{const image=new Image();image.crossOrigin='anonymous';image.onload=()=>resolve();image.onerror=reject;image.src=new URL('./media/cover.png',document.baseURI).href})
  ]).then(([model,feature])=>{if(disposed)return;world.add(model.scene);setStatus('Three r'+THREE.REVISION+' · '+feature.label+' · model ready')}).catch(e=>setError(String(e)))
  return()=>{disposed=true;observer.disconnect();controls.dispose();renderer.setAnimationLoop(null);world.traverse(o=>{if((o as THREE.Mesh).isMesh){const m=o as THREE.Mesh;m.geometry.dispose();const materials=Array.isArray(m.material)?m.material:[m.material];materials.forEach(m=>m.dispose())}});texture.dispose();renderer.dispose();renderer.domElement.remove()}
 },[])
 const save=async(next:Settings)=>{try{const saved=await settings.put(next,'main');setData(saved.value);setError('')}catch{setError('Save failed')}}
 return <main><h1>Ordinary application</h1><p role="status">{status}</p>{error&&<p role="alert">{error}</p>}<div ref={scene} className="scene"/>
 <img src={new URL('./media/cover.png',document.baseURI).href} alt="App cover"/>
 <video src={new URL('./media/clip.mp4',document.baseURI).href} controls playsInline preload="none" aria-label="App video"/>
 <p>Saved count: {data.count??0}</p><button onClick={()=>void save({count:(data.count??0)+1})}>Save count</button>
 <button onClick={async()=>{const image=await app.assets.pick({kind:'image'});if(image)await save({image})}}>Upload image</button>
 {data.image&&<AppImage asset={data.image} alt="User image"/>}
 </main>
}
createRoot(document.getElementById('root')!).render(<App/> )
