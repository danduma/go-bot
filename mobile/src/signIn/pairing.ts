/** What a QR code or connection string holds: where Kami runs, and a code that signs in once. */
export type Pairing = { server: string; code: string }

/** Reads `kami-pair:v1:` followed by base64url JSON. Anything else gives nothing. */
export function readPairing(text: string): Pairing | undefined {
  // Copied text may have been wrapped. The format itself has no spaces.
  const data = /^kami-pair:v1:([\w-]+)$/.exec(text.replace(/\s/g, ''))?.[1]
  if (!data) return
  try {
    const bytes = atob(data.replace(/-/g, '+').replace(/_/g, '/'))
    const value = JSON.parse(decodeURIComponent(Array.from(bytes, byte => '%' + byte.charCodeAt(0).toString(16).padStart(2, '0')).join('')))
    if (typeof value?.server === 'string' && value.server && typeof value.code === 'string' && value.code) return { server: value.server, code: value.code }
  } catch { /* Not a pairing. */ }
}
