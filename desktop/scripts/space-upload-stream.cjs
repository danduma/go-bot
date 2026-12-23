// Opt-in end-to-end check: a 100 MiB request passes through the real gateway
// into the real Space store without materializing the entire body in JS.
const assert = require('node:assert/strict')
const { gateway } = require('../electron/gateway.cjs')
const total = 100 * 1024 * 1024, chunk = new Uint8Array(64 * 1024).fill(71)
const boundary = 'space-stream-test', encode = value => new TextEncoder().encode(value)
let produced = 0, peak = process.memoryUsage().rss, atStart
const body = new ReadableStream({
 start(controller) { controller.enqueue(encode('--' + boundary + '\r\nContent-Disposition: form-data; name="file"; filename="large.bin"\r\nContent-Type: application/octet-stream\r\n\r\n')) },
 pull(controller) {
  if (produced < total) { controller.enqueue(chunk); produced += chunk.length; peak = Math.max(peak, process.memoryUsage().rss) }
  else { controller.enqueue(encode('\r\n--' + boundary + '--\r\n')); controller.close() }
 }
})
const proxy = gateway({ root: '/unused', getController: () => process.env.SPACES_BACKEND, fetchImpl: (...args) => { if (atStart === undefined) atStart = produced; return fetch(...args) } })
async function run() {
 const reply = await proxy(new Request('kami://desktop/v1/spaces/' + process.env.SPACES_ID + '/assets', { method: 'POST', headers: { 'Content-Type': 'multipart/form-data; boundary=' + boundary }, body, duplex: 'half' }))
 assert.equal(reply.status, 200, await reply.clone().text())
 const asset = await reply.json()
 assert.equal(asset.bytes, total)
 assert.ok(atStart < total, 'gateway buffered the request before sending')
 const response = await proxy(new Request('kami://desktop/v1/spaces/' + process.env.SPACES_ID + '/assets/' + asset.id + '/content', { headers: { Range: 'bytes=2097152-2097155' } }))
 assert.equal(response.status, 206)
 assert.equal(response.headers.get('content-range'), 'bytes 2097152-2097155/' + total)
 assert.ok(response.headers.get('etag')); assert.match(response.headers.get('cache-control'), /immutable/)
 assert.equal(await response.text(), 'GGGG')
 console.log(JSON.stringify({ uploadedBytes: total, producedBeforeFetch: atStart, peakNodeRSS: peak, range: 206 }))
}
run().catch(error => { console.error(error); process.exitCode=1 })
