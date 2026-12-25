// Runs the page's real runtime, read from stdin, the way a client's frame does.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'

const code = readFileSync(0, 'utf8')
const settle = () => new Promise(resolve => setImmediate(resolve))

function page() {
  const sent = [], errors = []
  let receive
  const parent = { postMessage: message => sent.push(message) }
  const window = { parent, addEventListener: (_, listener) => { receive = listener } }
  vm.runInNewContext(code, {
    window, crypto, Uint8Array, Map, Set, Promise, Error, Object,
    // Requests keep a timeout; nothing may repeat by itself.
    setTimeout: (run, wait) => { if (!wait) { try { run() } catch (error) { errors.push(error.message) } } return 1 },
    clearTimeout: () => {},
    setInterval: () => { throw Error('the page polls') },
  })
  return { window, sent, errors, tell: (data, source = parent) => receive({ data, source }) }
}
const changed = sequence => ({ channel: 'kami-app-changed', value: { sequence, dataUpdatedAt: 'at-' + sequence } })
const plain = value => JSON.parse(JSON.stringify(value))

{
  const { window, sent, tell } = page(), heard = [], also = []
  const stop = window.kami.subscribe(state => heard.push(state.sequence))
  assert.deepEqual(sent.map(m => m.method), ['state.read'])
  tell({ channel: 'kami-app-result', id: sent[0].id, value: { sequence: 'b:1', dataUpdatedAt: 'at' } })
  await settle()
  assert.deepEqual(heard, ['b:1'])
  window.kami.subscribe(state => also.push(plain(state)))
  tell(changed('b:2'))
  assert.deepEqual(heard, ['b:1', 'b:2'])
  assert.deepEqual(also, [{ sequence: 'b:2', dataUpdatedAt: 'at-b:2' }])
  // The first value was asked for before the change, so it is old by now.
  tell({ channel: 'kami-app-result', id: sent[1].id, value: { sequence: 'b:1', dataUpdatedAt: 'at' } })
  await settle()
  assert.equal(also.length, 1)
  tell(changed('b:9'), {})
  assert.equal(heard.length, 2, 'a message from another window was believed')
  stop()
  window.kamiReceive(changed('b:3'))
  assert.equal(heard.length, 2)
  assert.equal(also.length, 2)
  assert.equal(sent.length, 2, 'the page asked again')
}
{
  const { window, errors, tell } = page(), heard = []
  window.kami.subscribe(() => { throw Error('broken listener') })
  window.kami.subscribe(state => heard.push(state.sequence))
  tell(changed('b:1'))
  assert.deepEqual(heard, ['b:1'])
  assert.deepEqual(errors, ['broken listener'])
}
