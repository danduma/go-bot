import { Directory, File, Paths } from 'expo-file-system'
import { sha256 } from 'js-sha256'
import type { AppStorage, StoredApp } from '../../frontend/src/apps/cache'

export function mobileAppStorage(account: string): AppStorage {
  const root = new Directory(Paths.document, 'app-cache', sha256(account))
  return {
    async read(id) {
      const file = new File(root, encodeURIComponent(id) + '.json')
      return file.exists ? JSON.parse(await file.text()) as StoredApp : undefined
    },
    async remove(id) {
      const file = new File(root, encodeURIComponent(id) + '.json')
      if (file.exists) file.delete()
    },
    async write(id, value) {
      root.create({ intermediates: true, idempotent: true })
      const file = new File(root, encodeURIComponent(id) + '.json')
      await file.write(JSON.stringify(value))
    },
  }
}

const timingFile = new File(Paths.document, 'chat-timings.json')
/** How long recent messages took. It holds no message and no name. */
export const chatTimingStore = {
  read: () => timingFile.exists ? timingFile.textSync() : null,
  write: (text: string) => { timingFile.write(text) },
}

/** Metadata and complete immutable builds live beside the existing page cache. */
export function mobileBuildDisk(account: string): import('./apps/download').BuildDisk {
  const root = new Directory(Paths.document, 'app-builds', sha256(account))
  return {
    async read(path) {
      const file = new File(root, path)
      return file.exists ? file.bytes() : undefined
    },
    async write(path, value) {
      const file = new File(root, path)
      file.parentDirectory.create({ intermediates: true, idempotent: true })
      const temporary = new File(file.uri + '.new')
      await temporary.write(value)
      await temporary.move(file, { overwrite: true })
    },
    async remove(path) {
      const folder = new Directory(root, path)
      if (folder.exists) folder.delete()
    },
    folder: path => new Directory(root, path).uri,
  }
}
