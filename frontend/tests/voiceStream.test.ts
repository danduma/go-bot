import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wav, DictationStream, DeviceTranscript, joinSpeech } from '../src/chat/voiceStream.ts'

test('PCM chunks are complete mono WAV files at their actual sample rate', () => {
 const data=wav(new Float32Array([-1,0,1]),24000)
 const view=new DataView(data)
 assert.equal(new TextDecoder().decode(data.slice(0,4)), 'RIFF')
 assert.equal(view.getUint32(4,true),42)
 assert.equal(view.getUint32(24,true),24000)
 assert.equal(view.getUint32(40,true),6)
 assert.equal(view.getInt16(44,true),-32768)
 assert.equal(view.getInt16(48,true),32767)
})
test('chunks stay ordered, partial text replaces itself, stop drains the last words', async () => {
 const events:string[]=[]; const sent:number[]=[]
 const stream=new DictationStream(async (chunk,emit) => {
  sent.push(chunk.byteLength)
  emit({text:'partial',final:false})
  await Promise.resolve()
  emit({text:chunk.byteLength===1?'first':'second',final:true})
 }, text=>events.push(text))
 stream.push(new ArrayBuffer(1)); stream.push(new ArrayBuffer(2))
 await stream.stop()
 assert.deepEqual(sent,[1,2])
 assert.deepEqual(events,['partial','first','first partial','first second'])
})
test('cancel drops queued chunks and late text', async () => {
 let release!:()=>void; let sent=0; const events:string[]=[]
 const stream=new DictationStream(async (_chunk,emit) => { sent++; await new Promise<void>(r=>release=r); emit({text:'late',final:true}) },text=>events.push(text))
 stream.push(new ArrayBuffer(1)); stream.push(new ArrayBuffer(2))
 await Promise.resolve(); stream.cancel(); release(); await stream.stop()
 assert.equal(sent,1); assert.deepEqual(events,[])
})
test('failed chunks stop the queue and report failure instead of a successful end', async () => {
 const stream=new DictationStream(async()=>{ throw new Error('provider unavailable') },()=>{})
 stream.push(new ArrayBuffer(1))
 await assert.rejects(stream.stop(),/provider unavailable/)
})
test('device recognition retains phrases across pauses and replaces interim text', () => {
 const transcript=new DeviceTranscript()
 assert.equal(transcript.update('hello',false),'hello')
 assert.equal(transcript.update('hello world',true),'hello world')
 assert.equal(transcript.update('next',false),'hello world next')
 assert.equal(transcript.update('next phrase',true),'hello world next phrase')
})

test('recording continues through digital silence and flushes its final short chunk', async () => {
 const { PCMChunks }=await import('../src/chat/voiceStream.ts')
 const chunks:ArrayBuffer[]=[]; const capture=new PCMChunks(48000,chunk=>chunks.push(chunk))
 capture.push(new Float32Array(48000*9))
 assert.equal(chunks.length,2)
 capture.flush()
 assert.deepEqual(chunks.map(chunk=>new DataView(chunk).getUint32(40,true)),[128000,128000,32000])
 assert.ok(chunks.every(chunk=>new DataView(chunk).getUint32(24,true)===16000))
})
test('Host text is delivered before the response ends and incomplete streams fail', async () => {
 const { readSpeech }=await import('../src/chat/voiceStream.ts')
 let controller!:ReadableStreamDefaultController<Uint8Array>
 const response=new Response(new ReadableStream({start(value){controller=value}}))
 const text:string[]=[]
 const reading=readSpeech(response,update=>text.push(update.text))
 controller.enqueue(new TextEncoder().encode('{"text":"hel","final":false}\n'))
 await new Promise(resolve=>setImmediate(resolve))
 assert.deepEqual(text,['hel'])
 controller.enqueue(new TextEncoder().encode('{"text":"hello","final":true}\n'));controller.close()
 await reading;assert.deepEqual(text,['hel','hello'])
 await assert.rejects(readSpeech(new Response('{"text":"cut off","final":false}\n'),()=>{}),/interrupted/)
})

test('a device recogniser ending with interim words retains them when it restarts', () => {
 const transcript=new DeviceTranscript()
 transcript.update('before the pause',false)
 transcript.endPhrase()
 assert.equal(transcript.update('after the pause',false),'before the pause after the pause')
 transcript.update('after the pause',true)
 transcript.endPhrase()
 assert.equal(transcript.update('third phrase',false),'before the pause after the pause third phrase')
})

test('Chinese and Japanese join without spaces; other languages keep them', async () => {
 for (const [before,after,joined] of [
  ['今天','天气','今天天气'],['コーヒー','を飲む','コーヒーを飲む'],['好。','Hello','好。Hello'],['今天','3点','今天3点'],['𠮷','野','𠮷野'],
  ['hello','world','hello world'],['오늘','날씨','오늘 날씨'],[' first\n',' second\n','first second'],['','天气','天气'],['今天','','今天'],
 ]) assert.equal(joinSpeech(before,after),joined)
 const heard:string[]=[], chunks=['今天','天气']
 const stream=new DictationStream(async (_chunk,emit)=>emit({text:chunks.shift()!,final:true}),text=>heard.push(text))
 stream.push(new ArrayBuffer(1)); stream.push(new ArrayBuffer(1)); await stream.stop()
 assert.deepEqual(heard,['今天','今天天气'])
 const device=new DeviceTranscript()
 device.update('今天',true); assert.equal(device.update('天气',false),'今天天气')
 device.endPhrase(); assert.equal(device.update('很好',true),'今天天气很好')
})
