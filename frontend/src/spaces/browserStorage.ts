import type { SpaceStorage, StoredSpace } from './cache'

// IndexedDB accommodates compiled pages and JSON beyond localStorage quotas.
export function browserSpaceStorage(account: string): SpaceStorage {
  let connection: Promise<IDBDatabase> | undefined
  function database() {
    return connection ??= new Promise((resolve, reject) => {
      const request = indexedDB.open('kami-spaces', 1)
      request.onupgradeneeded = () => request.result.createObjectStore('views')
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
  }
  async function access(id: string, value?: StoredSpace, remove = false): Promise<StoredSpace | undefined> {
    const db = await database()
    return new Promise((resolve, reject) => {
      const tx = db.transaction('views', value || remove ? 'readwrite' : 'readonly')
      const store = tx.objectStore('views'), key = account + '/' + id
      const request = remove ? store.delete(key) : value ? store.put(value, key) : store.get(key)
      tx.oncomplete = () => resolve(value ? undefined : request.result)
      tx.onerror = () => reject(tx.error)
      tx.onabort = () => reject(tx.error)
    })
  }
  return { read: id => access(id), write: async (id, value) => { await access(id, value) }, remove: async id => { await access(id, undefined, true) } }
}
