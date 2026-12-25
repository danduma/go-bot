// Runs what the test sends and says what came of it, with the name of the page that ran it.
const say = (name, value) => { if (kamiNative.postMessage(JSON.stringify([name, value])) === false) setTimeout(say, 100, name, value) }
kamiNative.onmessage = async event => {
  let result
  try { result = await (0, eval)(event.data) } catch (error) { result = 'failed: ' + error.message }
  say(document.title, result ?? null)
}
say('loaded', document.title)
