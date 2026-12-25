import type { AppStorage, StoredApp } from './cache'
import type { RecordSnapshot } from './records.ts'

// IndexedDB accommodates compiled pages and JSON beyond localStorage quotas.
export function browserAppStorage(account: string): AppStorage {
  let connection: Promise<IDBDatabase> | undefined
  function database() {
    return connection ??= new Promise((resolve, reject) => {
      const request = indexedDB.open('kami-apps', 2)
      request.onupgradeneeded = () => {
        for (const name of ['views', 'records']) if (!request.result.objectStoreNames.contains(name)) request.result.createObjectStore(name)
      }
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
  }
  async function access<T>(name: string, id: string, value?: T, remove = false): Promise<T | undefined> {
    const db = await database()
    return new Promise((resolve, reject) => {
      const tx = db.transaction(name, value || remove ? 'readwrite' : 'readonly')
      const store = tx.objectStore(name), key = account + '/' + id
      const request = remove ? store.delete(key) : value ? store.put(value, key) : store.get(key)
      tx.oncomplete = () => resolve(value ? undefined : request.result)
      tx.onerror = () => reject(tx.error)
      tx.onabort = () => reject(tx.error)
    })
  }
  return {
    read: id => access<StoredApp>('views', id), write: async (id, value) => { await access('views', id, value) }, remove: async id => { await access('views', id, undefined, true) },
    records: { read: id => access<RecordSnapshot>('records', id), write: async (id, value) => { await access('records', id, value) }, remove: async id => { await access('records', id, undefined, true) } },
  }
}
