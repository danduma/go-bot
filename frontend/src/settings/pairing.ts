/** What the phone scans or pastes. Both carry the same text, described in docs/api.md. */
export function pairingText(server: string, code: string) {
  const bytes = new TextEncoder().encode(JSON.stringify({ server, code }))
  return 'kami-pair:v1:' + btoa(String.fromCharCode(...bytes)).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '')
}

function parse(text: string) {
  try { return new URL(text) } catch { return undefined }
}

/** Whether an address only reaches the computer it is used on. */
export function onlyThisComputer(address: string) {
  const host = parse(address)?.hostname ?? ''
  return host === 'localhost' || host.endsWith('.localhost') || host === '[::1]' || /^127\./.test(host)
}

/**
 * The server address meant by what someone typed. Without a scheme, IP
 * addresses and names of a home network use HTTP and all others HTTPS, as
 * Tailscale Serve does. HTTP then also takes over the port of `current`, the
 * address this client uses, unless another one was typed.
 */
export function phoneAddress(typed: string, current: string) {
  const text = typed.trim()
  let url = parse(/^[a-z][a-z\d+.-]*:\/\//i.test(text) ? text : 'http://' + text)
  if (!url || !url.hostname || url.username || url.password || !['http:', 'https:'].includes(url.protocol)) return undefined
  if (!text.includes('://')) {
    const host = url.hostname
    const local = host.startsWith('[') || /^[\d.]+$/.test(host) || !host.includes('.') || /\.(local|lan|home|internal|localhost)$/.test(host) || host.endsWith('.home.arpa')
    const port = /:\d+$/.test(text.split('/')[0])
    if (!local) url = parse('https://' + text)!
    else if (!port && current.startsWith('http:')) url.port = parse(current)?.port ?? ''
  }
  return url.origin
}
