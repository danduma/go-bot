const requestTime = 20_000
// The slowest steady upload that still completes, in bytes per second.
const slowestUpload = 32 * 1024

/** How long a request may take. Uploads get time for the bytes they carry. */
export function requestDeadline(files: { size: number }[] = []) {
  return requestTime + (files.length ? 40_000 + files.reduce((total, file) => total + file.size, 0) / slowestUpload * 1000 : 0)
}
