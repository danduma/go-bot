import test from 'node:test'
import assert from 'node:assert/strict'
import {groupTimeline,type Presentation} from '../src/team/presentations.ts'
import {groupDisplayBlocks} from '../src/chat/transcript.ts'

test('coordinator deliveries use ordinary media classification and never change Team sequence',()=>{
 const messages=[{id:'user',seq:'12',at:new Date(1000).toISOString(),sender:{kind:'user' as const,id:'user',name:'User'},content:[{type:'text' as const,text:'Deliver files'}],targets:[]}]
 const p:Presentation={sessionId:'coordinator',event:{seq:9,time:2000,data:{turn:1,delivery:true,message:{id:'delivery/9',blocks:[{id:'i',type:'file',file:{source:'presented',path:'/workspace/image.png'},name:'image.png'},{id:'f',type:'file',file:{source:'presented',path:'/workspace/report.pdf'},name:'report.pdf'},{id:'v',type:'file',file:{source:'presented',path:'/workspace/clip.mp4'},name:'clip.mp4'}]}}}}
 const rows=groupTimeline(messages,[p]);assert.equal(rows.length,2);assert.deepEqual(messages.map(m=>m.seq),['12']);assert.equal(rows[1].sender.kind,'coordinator');assert.equal(rows[1].presentation,p)
 assert.deepEqual(groupDisplayBlocks(p.event.data.message.blocks,{}).map(b=>b.type),['image-row','file','video'])
})


test('equal timestamps retain the canonical Team message order', () => {
  const rows = ['z', 'a'].map((id, index) => ({ id, seq: String(index + 1), at: new Date(1000).toISOString(), sender: { kind: 'bot' as const, id: 'bot', name: 'Member' }, content: [], targets: [] }))
  assert.deepEqual(groupTimeline(rows, []).map(row => row.id), ['z', 'a'])
})
