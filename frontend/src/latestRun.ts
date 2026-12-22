/**
 * Requests that arrive while the work is running share one more run after it, so
 * a burst of changes costs two loads and the last one always sees the newest data.
 */
export function latestRun(work: () => Promise<void>) {
  let running: Promise<void> | undefined, next: Promise<void> | undefined
  return function run(): Promise<void> {
    if (!running) return running = work().finally(() => { running = undefined })
    return next ??= running.catch(() => {}).then(() => { next = undefined; return run() })
  }
}
