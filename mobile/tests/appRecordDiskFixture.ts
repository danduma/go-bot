import { existsSync, mkdirSync, rmSync } from 'node:fs'
import { copyFile, readFile, rename, writeFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { mobileRecordStorage } from '../src/apps/records.ts'
import type { RecordDisk } from '../src/apps/records.ts'

/** Run the production adapter over real files at the native Expo boundary. */
export async function expoRecordDisk(root: string, checkpoint: (step: string) => void = () => {}) {
  class Directory {
    uri: string
    constructor(...parts: (string | Directory)[]) { this.uri = join(...parts.map(p => typeof p === 'string' ? p : p.uri)) }
    get exists() { return existsSync(this.uri) }
    create() { mkdirSync(this.uri, { recursive: true }) }
    delete() { rmSync(this.uri, { recursive: true }) }
  }
  class File {
    uri: string
    constructor(...parts: (string | Directory)[]) { this.uri = join(...parts.map(p => typeof p === 'string' ? p : p.uri)) }
    get exists() { return existsSync(this.uri) }
    get parentDirectory() { return new Directory(dirname(this.uri)) }
    text() { return readFile(this.uri, 'utf8') }
    write(value: string) { return writeFile(this.uri, value) }
    async copy(destination: File, options?: { overwrite?: boolean }) {
      // Expo iOS removes the destination first for both copy and move.
      if (options?.overwrite && destination.exists) rmSync(destination.uri)
      checkpoint('backup-removed')
      await copyFile(this.uri, destination.uri)
    }
    async move(destination: File, options?: { overwrite?: boolean }) {
      if (options?.overwrite && destination.exists) rmSync(destination.uri)
      checkpoint('primary-removed')
      await rename(this.uri, destination.uri)
      this.uri = destination.uri
      checkpoint('primary-replaced')
    }
  }
  const source = await readFile(new URL('../src/appStorage.ts', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
  const exports: { mobileRecordDisk?: (account: string) => RecordDisk } = {}
  const require = createRequire(import.meta.url)
  runInNewContext(compiled, { exports, require(name: string) {
    if (name === 'expo-file-system') return { Directory, File, Paths: { document: root } }
    if (name === './apps/records') return { mobileRecordStorage }
    return require(name)
  } })
  return exports.mobileRecordDisk!('synthetic-account')
}
