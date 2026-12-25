import { Directory, File, Paths } from 'expo-file-system'
import { sha256 } from 'js-sha256'
import { deleteAppData } from '../../modules/app-view'
import { appPath } from '../../../frontend/src/apps/bridge'
import { mobileAppStorage, mobileBuildDisk } from '../appStorage'
import { MobileAppMedia } from '../appMedia'
import type { Controller } from '../api'
import { appDeadline } from '../deadline'
import { AppLibrary } from './library'
import { MobileAppCache } from './cache'

// Native page storage may remain busy until next launch. Remember deletions on disk.
function pendingDeletions(account: string) {
  const folder = new Directory(Paths.document, 'app-deletions', sha256(account))
  return {
    async run(id: string) {
      folder.create({ intermediates: true, idempotent: true })
      const file = new File(folder, encodeURIComponent(id))
      await file.write(id)
      try { await deleteAppData(id); if (file.exists) file.delete() } catch { /* Retry on next start. */ }
    },
    async retry() {
      if (!folder.exists) return
      for (const file of folder.list()) {
        if (!(file instanceof File)) continue
        try { await deleteAppData(await file.text()); file.delete() } catch { /* Still in use, or iOS 16. */ }
      }
    },
  }
}

export function mobileAppCache(api: Controller) {
  const account = api.profile.server + '/' + api.profile.account
  const pending = pendingDeletions(account), storage = mobileAppStorage(account)
  const builds = new AppLibrary(mobileBuildDisk(account), async (id, build, path) => {
    const response = await api.response(appPath(id) + '/builds/' + encodeURIComponent(build) + '/files/' + path.split('/').map(encodeURIComponent).join('/'))
    return new Uint8Array(await response.arrayBuffer())
  }, value => sha256(value))
  void pending.retry().catch(() => {})
  return new MobileAppCache((path, options) => api.request(path, options, appDeadline(path)), {
    ...storage,
    async remove(id) { await storage.remove(id); await pending.run(id) },
  }, builds, new MobileAppMedia(api))
}
