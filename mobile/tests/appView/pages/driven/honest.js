// Apps that send a lot and mean no harm. What Kami refuses for now they send again a little later.
const later = () => new Promise(done => setTimeout(done, 100))
/** Sends the newest thing it was given. Older ones that are still waiting no longer matter. */
const newest = () => {
  let next, sending
  const send = async () => {
    while (next) {
      if (kamiNative.postMessage(next) === false) await later()
      else next = ''
    }
    sending = undefined
  }
  return { save: text => { next = text; sending ??= Promise.resolve().then(send) }, saved: () => sending }
}
const often = async (times, pause, make) => {
  const { save, saved } = newest()
  for (let i = 1; i <= times; i++) { save(make(i)); await new Promise(done => setTimeout(done, pause)) }
  await saved()
  return times
}
window.honest = {
  // The whole drawing after every stroke, 20 a second, 4 KB more each time.
  drawing: () => often(400, 50, stroke => JSON.stringify(['drawing', stroke, 'x'.repeat(stroke * 4096)])),
  // A record of nearly the largest size, with every frame.
  record: () => often(900, 16, frame => JSON.stringify(['record', frame, 'x'.repeat(250 * 1024)])),
  async firstStart() {
    for (let i = 1; i <= 12000; i++) while (kamiNative.postMessage(JSON.stringify(['small', i])) === false) await later()
    return 12000
  },
}
