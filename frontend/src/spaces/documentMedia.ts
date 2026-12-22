export type SpaceMediaConfig = { baseURL: string; query: string; preview: boolean; labels?: Record<string, string> }
export function mediaDocument(html: string, config?: SpaceMediaConfig) {
  if (!config) return html
  const account = new URLSearchParams(config.query).get('userId') ?? '-'
  const appBase = config.baseURL.replace(/\/assets\/$/, '/app/' + encodeURIComponent(account) + '/')
  const setup = '<script>window.__goBotSpaceMedia=' + JSON.stringify(config).replace(/</g, '\\u003c') + ';</script>'
  // Contain the application at the frame/SDK boundary. Local buffers and normal
  // JS/WASM execution are application capabilities, not additional Host access.
  const policy = [
    "default-src 'none'",
    "script-src 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval' data: blob: " + appBase,
    "style-src 'unsafe-inline' " + appBase,
    'img-src data: blob: ' + appBase + ' ' + config.baseURL,
    'media-src data: blob: ' + appBase + ' ' + config.baseURL,
    'font-src data: blob: ' + appBase,
    'connect-src data: blob: ' + appBase,
    'worker-src data: blob: ' + appBase,
    "frame-src 'none'",
    "form-action 'none'",
    'base-uri ' + appBase,
  ].join('; ')
  const escape = (value: string) => value.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;')
  // Native modules, CSS, models and their sidecars resolve against the ordinary
  // published directory. Application source and resource layout stay untouched.
  // The platform's head comes before every author byte, so the policy applies
  // whatever the document contains. The parser merges the author's own doctype,
  // html and head tags into this one.
  return '<!doctype html><html' + (config.preview ? ' inert aria-hidden="true"' : '') + '><head><meta http-equiv="Content-Security-Policy" content="' + escape(policy) + '"><base href="' + escape(appBase) + '">' + setup + html
}
export const mediaLabelKeys = ['Read-only preview', 'File unavailable.', 'Processing video…', 'Retry', 'Download'] as const
