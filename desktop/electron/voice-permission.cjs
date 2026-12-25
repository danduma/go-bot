const { APP_ORIGIN } = require('./gateway.cjs')
function microphonePermission(contents, owner, permission, details, mainFrame) {
  if (!owner || contents !== owner || !mainFrame || permission !== 'media') return false
  const url = details.requestingUrl || details.securityOrigin || details.embeddingOrigin
  if (url !== APP_ORIGIN && !url?.startsWith(APP_ORIGIN + '/')) return false
  const types = details.mediaTypes || (details.mediaType ? [details.mediaType] : [])
  return types.length > 0 && types.every(type => type === 'audio')
}
module.exports = { microphonePermission }
