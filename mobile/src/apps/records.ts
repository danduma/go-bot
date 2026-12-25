import type { RecordStorage, RecordStatus } from '../../../frontend/src/apps/records.ts'
import type { AppCache } from '../../../frontend/src/apps/cache.ts'
export type RecordDisk = {
  read(path: string): Promise<string | undefined>
  write(path: string, value: string): Promise<void>
  remove(path: string): Promise<void>
}

/** A single subscription feeds both the SDK's watches and Kami's sync notice. */
export function watchMobileRecords(cache: AppCache, id: string, tell: () => void, status: (value: RecordStatus) => void) {
  const records = cache.records(id)
  let live = true
  const update = () => {
    tell()
    void records.status().then(value => { if (live) status(value) }, () => {
      if (live) status({ pending: 0, error: 'storage_failed' })
    })
  }
  const stop = records.watch(update)
  update()
  void cache.syncRecords(id).catch(() => {})
  return () => { live = false; stop() }
}

/** The account's native disk is outside every page origin and build folder. */
export function mobileRecordStorage(disk: RecordDisk): RecordStorage {
  const folder = (id: string) => encodeURIComponent(id)
  return {
    async read(id) {
      const text = await disk.read(folder(id) + '/records.json')
      return text === undefined ? undefined : JSON.parse(text)
    },
    async write(id, value) {
      await disk.write(folder(id) + '/records.json', JSON.stringify(value))
    },
    remove: id => disk.remove(folder(id)),
  }
}
