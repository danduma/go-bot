export type BuildFile = { path: string; size: number; sha256: string }
export type Build = { id: string; bytes: number; files: BuildFile[] }
export type BuildDisk = {
  read(path: string): Promise<Uint8Array | undefined>
  write(path: string, value: Uint8Array): Promise<void>
  remove(path: string): Promise<void>
  folder(path: string): string
}
export type FetchFile = (app: string, build: string, path: string) => Promise<Uint8Array>
export const appFolder = (id: string) => encodeURIComponent(id)
export const buildFolder = (id: string, build: string) => appFolder(id) + '/builds/' + encodeURIComponent(build)

/** The final directory exists before it is opened; a running page never follows a rename. */
export async function download(disk: BuildDisk, fetchFile: FetchFile, hash: (value: Uint8Array) => string,
  id: string, build: Build, progress: (loaded: number, total: number) => void, alive: () => void) {
  const root = appFolder(id), folder = buildFolder(id, build.id)
  let loaded = 0
  progress(loaded, build.bytes)
  if (!build.files.some(file => file.path === 'index.html')) throw Error('Missing index.html')
  for (const file of build.files) {
    // These paths become native filesystem paths, not URL paths.
    if (!file.path || file.path.startsWith('/') || file.path.includes('\\') || file.path.split('/').some(part => !part || part === '.' || part === '..')) throw Error('Invalid build path')
    if (!/^[a-f0-9]{64}$/.test(file.sha256)) throw Error('Invalid file hash')
    const blob = root + '/blobs/' + file.sha256
    let content = await disk.read(blob)
    if (!content || content.length !== file.size || hash(content) !== file.sha256) {
      content = await fetchFile(id, build.id, file.path)
      alive()
      if (content.length !== file.size || hash(content) !== file.sha256) throw Error('File hash mismatch: ' + file.path)
      await disk.write(blob, content)
    }
    alive()
    // A copy, not a symlink: native views refuse links inside a build.
    await disk.write(folder + '/' + file.path, content)
    loaded += file.size
    progress(loaded, build.bytes)
  }
  alive()
  return disk.folder(folder)
}
