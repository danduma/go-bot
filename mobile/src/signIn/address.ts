import { SignInProblem } from './strings.ts'

/** What an address says to a request that carries nothing about the user. */
export type Reply = 'ready' | 'other' | 'certificate' | 'none'

/** This device or the network around it, where servers often have no certificate. */
function isLocal(host: string) {
  if (host.startsWith('[')) return /^\[(::1\]|f[cd]|fe[89ab])/i.test(host)
  const ip = /^(\d+)\.(\d+)\.\d+\.\d+$/.exec(host)
  if (!ip) return !host.includes('.') || /\.(local|localhost|lan|home|internal|home\.arpa)$/i.test(host)
  const [a, b] = [Number(ip[1]), Number(ip[2])]
  return a === 127 || a === 10 || a === 192 && b === 168 || a === 172 && b >= 16 && b < 32 || a === 169 && b === 254
}

/** Adds the scheme to an address typed without one: HTTPS, or HTTP where a local
 *  server speaks only that. `ask` must not send anything about the user. */
export async function reachServer(address: string, ask: (server: string) => Promise<Reply>) {
  const raw = address.trim()
  if (!raw || /^https?:|:\/\//i.test(raw)) return raw
  const secure = 'https://' + raw
  let host = ''
  // An address that is not valid is explained when it is normalized.
  try { host = /[\s\\@?#]/.test(raw) ? '' : new URL(secure).hostname } catch { /* As above. */ }
  if (!host || !isLocal(host)) return secure
  const answer = await ask(secure)
  if (answer === 'ready' || answer === 'other') return secure
  // Whoever answers there cannot be trusted, so HTTP must not hide it.
  if (answer === 'certificate') throw new SignInProblem('untrustedCertificate')
  if (await ask('http://' + raw) === 'ready') return 'http://' + raw
  throw new Error('unreachable')
}

/** Whether a failed HTTPS request failed on the server's certificate. The system only gives a message. */
export function certificateProblem(message: string, host: string, system: string) {
  return /certificate|certpath|trust anchor|chain validation|not verified/i.test(message)
    || system === 'ios' && message.includes(host.replace(/^\[|\]$/g, ''))
}
