import test from 'node:test'
import assert from 'node:assert/strict'
import vectors from '../../api/pairing-vectors.json' with { type: 'json' }
import { onlyThisComputer, pairingText, phoneAddress } from '../src/settings/pairing.ts'

test('the pairing text matches the vectors shared with the phone', () => {
  assert.ok(vectors.length)
  for (const { server, code, text } of vectors) {
    assert.equal(pairingText(server, code), text)
    assert.deepEqual(JSON.parse(Buffer.from(text.slice('kami-pair:v1:'.length), 'base64url').toString()), { server, code })
  }
})

test('a typed address gets the scheme and port its server most likely uses', () => {
  const local = 'http://127.0.0.1:8080'
  for (const [typed, current, wanted] of [
    ['laptop.example.ts.net', local, 'https://laptop.example.ts.net'],
    ['kami.example.com:8443', local, 'https://kami.example.com:8443'],
    ['192.168.1.20', local, 'http://192.168.1.20:8080'],
    ['192.168.1.20:9000', local, 'http://192.168.1.20:9000'],
    ['192.168.1.20:80', local, 'http://192.168.1.20'],
    ['100.64.0.1', 'https://kami.example.com', 'http://100.64.0.1'],
    ['laptop.local', local, 'http://laptop.local:8080'],
    ['laptop', local, 'http://laptop:8080'],
    ['[fd00::1]:8080', local, 'http://[fd00::1]:8080'],
    ['http://kami.example.com', local, 'http://kami.example.com'],
    [' https://kami.example.com/settings/phone ', local, 'https://kami.example.com'],
    ['', local, undefined], ['two words', local, undefined], ['ftp://example.com', local, undefined],
    ['https://name:secret@example.com', local, undefined],
  ] as const) assert.equal(phoneAddress(typed, current), wanted, typed)
})

test('addresses that only reach this computer are recognised', () => {
  for (const address of ['http://localhost:8080', 'http://127.0.0.1', 'http://[::1]:8080']) assert.equal(onlyThisComputer(address), true, address)
  for (const address of ['http://192.168.1.20:8080', 'https://localhost.example.com', '']) assert.equal(onlyThisComputer(address), false, address)
})
