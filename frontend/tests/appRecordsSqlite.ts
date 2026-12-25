// Contract peer for the client tests: execute the Host's production SQL against
// real SQLite. This does not verify the Go HTTP wrapper (a separate compiler lane).
import { DatabaseSync } from 'node:sqlite'
import { readFileSync } from 'node:fs'
import type { AppRequest } from '../src/apps/bridge.ts'
import type { AppRecord, RecordMutation } from '../src/apps/records.ts'
const source = readFileSync(new URL('../../internal/apps/records.go', import.meta.url), 'utf8')
const sql = (name: string) => source.match(new RegExp('const ' + name + ' = `([\\s\\S]*?)`'))![1]
export function sqlitePeer(file: string) {
  const db = new DatabaseSync(file)
  db.exec(sql('recordsSchema'))
  let offline = false, lostReply = false
  const record = (row: any): AppRecord => ({ collection: row.collection, id: row.id, value: JSON.parse(row.value), position: Number(row.position), deleted: !!row.deleted, updatedAt: row.updated_at })
  const result = (row: any) => ({ changeId: row.change_id, operation: row.operation, record: record(row), position: Number(row.position) })
  const request: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
    if (offline) throw Error('offline')
    if (options?.method === 'POST') {
      const batch = JSON.parse(String(options.body)) as { changes: RecordMutation[] }
      db.exec('BEGIN IMMEDIATE')
      let transaction = true
      try {
        const results = batch.changes.map(change => {
          const previous: any = db.prepare('SELECT * FROM changes WHERE change_id=?').get(change.changeId)
          if (previous) {
            if (previous.request !== JSON.stringify(change)) throw Error('change_id_reused')
            return { ...result(previous), replayed: true }
          }
          db.prepare('INSERT OR IGNORE INTO collections VALUES(?)').run(change.collection)
          const old: any = db.prepare(sql('recordReadSQL')).get(change.collection, change.id)
          if (!old && change.operation === 'patch') throw Error('record_missing')
          const deleted = !!old?.deleted || change.operation === 'delete'
          const value = deleted ? {} : { ...(old ? JSON.parse(old.value) : {}), ...change.value }
          const logged = db.prepare(sql('recordLogSQL')).run(change.changeId, JSON.stringify(change), change.collection, change.id, change.operation, JSON.stringify(value), Number(deleted), '2026-12-25T00:00:00Z')
          db.prepare(sql('recordSaveSQL')).run(change.collection, change.id, JSON.stringify(value), Number(deleted), logged.lastInsertRowid, '2026-12-25T00:00:00Z')
          return result(db.prepare('SELECT * FROM changes WHERE change_id=?').get(change.changeId))
        })
        db.exec('COMMIT'); transaction = false
        if (lostReply) { lostReply = false; throw Error('lost acknowledgement') }
        return { results, position: results.at(-1)?.position ?? 0 } as T
      } catch (error) { if (transaction) db.exec('ROLLBACK'); throw error }
    }
    const after = Number(new URL(path, 'https://kami.invalid').searchParams.get('after'))
    const rows = db.prepare(sql('recordAfterSQL')).all(after, 2)
    return { changes: rows.map(result), position: rows.length ? Number(rows.at(-1)!.position) : after, more: rows.length === 2 } as T
  }
  return { request, db, offline: (value: boolean) => { offline = value }, loseReply: () => { lostReply = true }, close: () => db.close() }
}
