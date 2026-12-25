import { ChatTimings, readInConsole, Saver, TimingLog, type Paint, type Timing } from '../../frontend/src/chat/timing.ts'

/** The first callback runs while the frame is being prepared. React Native draws on
 *  another thread, so only the next callback knows that the frame has been shown. */
export const shownFrame: Paint = (before, after) => {
  requestAnimationFrame(() => {
    before()
    requestAnimationFrame(() => after(performance.now()))
  })
}

type Send = (timing: Timing) => Promise<unknown>
let phone: ChatTimings | undefined
let sendFromPhone: Send
/** The timings of this app, for every chat in it. */
export function phoneTimings(store: ConstructorParameters<typeof TimingLog>[0], send: Send) {
  sendFromPhone = send
  if (phone) return phone
  const log = new TimingLog(store, timing => sendFromPhone(timing))
  readInConsole(log) // In a development build.
  const saver = new Saver(log)
  return phone = new ChatTimings(shownFrame, timing => saver.save(timing), () => saver.flush())
}
