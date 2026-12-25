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
      file.write(JSON.stringify(value))
    },
  }
}

const timingFile = new File(Paths.document, 'chat-timings.json')
/** How long recent messages took. It holds no message and no name. */
export const chatTimingStore = {
  read: () => timingFile.exists ? timingFile.textSync() : null,
  write: (text: string) => { timingFile.write(text) },
}
