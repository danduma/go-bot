const { test } = require('node:test')
const assert = require('node:assert/strict')
const { microphonePermission } = require('../electron/voice-permission.cjs')
test('only the Kami main frame may request microphone capture', () => {
 const frame={url:'kami://desktop/'}; const contents={mainFrame:frame}
 assert.equal(microphonePermission(contents,contents,'media',{mediaTypes:['audio'],requestingUrl:frame.url},true),true)
 assert.equal(microphonePermission(contents,contents,'media',{mediaTypes:['video'],requestingUrl:frame.url},true),false)
 assert.equal(microphonePermission(contents,contents,'media',{mediaTypes:['audio','video'],requestingUrl:frame.url},true),false)
 assert.equal(microphonePermission({},contents,'media',{mediaTypes:['audio'],requestingUrl:frame.url},true),false)
 assert.equal(microphonePermission(contents,contents,'media',{mediaTypes:['audio'],requestingUrl:'https://evil.invalid/'},true),false)
 assert.equal(microphonePermission(contents,contents,'media',{mediaTypes:['audio'],requestingUrl:frame.url},false),false)
})
test('desktop reload opens the speech settings route', async () => {
 const fs=require('node:fs/promises'),os=require('node:os'),path=require('node:path')
 const {gateway}=require('../electron/gateway.cjs')
 const root=await fs.mkdtemp(path.join(os.tmpdir(),'kami-speech-route-'))
 try {
  await fs.writeFile(path.join(root,'index.html'),'<html>settings</html>')
  const response=await gateway({root,getController:()=>''})(new Request('kami://desktop/settings/speech'))
  assert.equal(response.status,200)
  assert.equal(await response.text(),'<html>settings</html>')
 } finally { await fs.rm(root,{recursive:true,force:true}) }
})
test('macOS packages microphone permission text in all nine languages', async () => {
 const fs=require('node:fs/promises'),path=require('node:path')
 const config=require('../forge.config.cjs').packagerConfig
 assert.equal(config.extraResource.length,9)
 for(const resource of config.extraResource) {
  const text=await fs.readFile(path.join(resource,'InfoPlist.strings'),'utf8')
  assert.match(text,/"NSMicrophoneUsageDescription" = ".+";/)
 }
})
test('Electron permission checks accept audio and reject camera requests', () => {
 const contents={}
 assert.equal(microphonePermission(contents,contents,'media',{mediaType:'audio',securityOrigin:'kami://desktop'},true),true)
 assert.equal(microphonePermission(contents,contents,'media',{mediaType:'video',securityOrigin:'kami://desktop'},true),false)
})
