import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { certificateProblem, reachServer, type Reply } from '../src/signIn/address.ts'
import { readPairing } from '../src/signIn/pairing.ts'

// The web client makes these texts. Both sides have to agree on them.
const vectors = JSON.parse(readFileSync(new URL('./pairingVectors.json', import.meta.url), 'utf8')) as {
  valid: { name: string; text: string; server: string; code: string }[]; invalid: string[]
}

for (const { name, text, server, code } of vectors.valid) {
  test(`reads a pairing text: ${name}`, () => {
    assert.deepEqual(readPairing(text), { server, code })
    // A long text gets line breaks and spaces when it is copied out of a message.
    assert.deepEqual(readPairing(`  ${text.slice(0, 30)}\n${text.slice(30)} \n`), { server, code })
  })
}
test('any other text is not a pairing', () => {
  for (const text of vectors.invalid) assert.equal(readPairing(text), undefined, text)
})

async function reach(address: string, answers: Record<string, Reply> = {}) {
  const asked: string[] = []
  const result = await reachServer(address, async url => { asked.push(url); return answers[url] ?? 'none' }).catch((error: Error) => error.message)
  return { result, asked }
}

test('a bare address uses HTTPS, without a trial over HTTP outside the local network', async () => {
  for (const address of ['mmbp.taildcfdb2.ts.net:42624', 'kami.example', '203.0.113.7:8080', '172.32.0.1', '11.0.0.1', '[2001:db8::1]:8080', 'fd.example:8080']) {
    assert.deepEqual(await reach(address, { ['http://' + address]: 'ready' }), { result: 'https://' + address, asked: [] })
  }
})
test('an address with its scheme stays as it was written', async () => {
  for (const address of ['http://kami.example:8080/base', 'HTTPS://192.168.1.10', 'http://127.0.0.1:8080', 'ftp://192.168.1.10', 'http:/192.168.1.10']) {
    assert.deepEqual(await reach(address), { result: address, asked: [] })
  }
})
const local = ['localhost:8080', '127.0.0.1:8080', '10.1.2.3:8080', '172.16.0.1', '172.31.255.1:80', '192.168.1.10:8080/base', '169.254.3.4:8080', 'studio.local:8080', 'studio.lan:8080', 'studio.home.arpa', 'studio:8080', '[::1]:8080', '[fd12::1]:8080', '[fe80::1]:8080']
test('a local address uses HTTPS where it answers', async () => {
  for (const address of local) for (const answer of ['ready', 'other'] as const) {
    assert.deepEqual(await reach(address, { ['https://' + address]: answer, ['http://' + address]: 'ready' }), { result: 'https://' + address, asked: ['https://' + address] })
  }
})
test('a local address uses HTTP where only that answers', async () => {
  for (const address of local) {
    assert.deepEqual(await reach(address, { ['http://' + address]: 'ready' }), { result: 'http://' + address, asked: ['https://' + address, 'http://' + address] })
  }
})
test('a bad certificate ends the search before HTTP is tried', async () => {
  assert.deepEqual(await reach('192.168.1.10', { 'https://192.168.1.10': 'certificate', 'http://192.168.1.10': 'ready' }), { result: 'untrustedCertificate', asked: ['https://192.168.1.10'] })
})
test('an HTTP reply that is not a ready server is not used', async () => {
  for (const answer of ['other', 'none'] as const) {
    assert.equal((await reach('192.168.1.10', { 'http://192.168.1.10': answer })).result, 'unreachable')
  }
})
test('only certificate failures count as such, on both systems', () => {
  const host = '192.168.1.10'
  for (const message of [
    'java.security.cert.CertPathValidatorException: Trust anchor for certification path not found.', 'Chain validation failed',
    'Hostname 192.168.1.10 not verified:', 'Unacceptable certificate: CN=example',
  ]) assert.equal(certificateProblem(message, host, 'android'), true, message)
  for (const message of ['Unable to parse TLS packet header', 'Failed to connect to /192.168.1.10:8080', 'The operation was aborted.']) {
    assert.equal(certificateProblem(message, host, 'android'), false, message)
  }
  // iOS translates its messages. Those about a certificate are the ones that name the server.
  assert.equal(certificateProblem('Das Zertifikat für diesen Server ist ungültig. … „192.168.1.10“ …', host, 'ios'), true)
  assert.equal(certificateProblem('このサーバの証明書は無効です。“[fd12::1]”', '[fd12::1]', 'ios'), true)
  assert.equal(certificateProblem('Es ist ein SSL-Fehler aufgetreten.', host, 'ios'), false)
})
