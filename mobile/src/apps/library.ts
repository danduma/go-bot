import { appFolder, buildFolder, download, type Build, type BuildDisk, type FetchFile } from './download.ts'

type Saved = { build?: string; ready?: string; deferred?: Build }
export type LocalBuild = Saved & { folder?: string; progress?: { loaded: number; total: number }; error?: boolean }
const encoder = new TextEncoder(), decoder = new TextDecoder()
const backgroundLimit = 25 * 1024 * 1024

/** Local build selection is independent of the Host and of the page's records. */
export class AppLibrary {
  private states = new Map<string, LocalBuild>()
  private loads = new Map<string, Promise<void>>()
  private flights = new Map<string, Promise<void>>()
  private listeners = new Map<string, Set<() => void>>()
  private opened = new Map<string, number>()
  private inside = new Set<string>()
  private deleted = new Set<string>()
  private writes = new Map<string, Set<Promise<void>>>()
  private disk: BuildDisk
  private fetchFile: FetchFile
  private hash: (data: Uint8Array) => string
  constructor(disk: BuildDisk, fetchFile: FetchFile, hash: (data: Uint8Array) => string) {
    this.disk = disk; this.fetchFile = fetchFile; this.hash = hash
  }
  get(id: string): LocalBuild {
    let value = this.states.get(id)
    if (!value) { value = {}; this.states.set(id, value) }
    return value
  }
  subscribe(id: string, fn: () => void) {
    let set = this.listeners.get(id)
    if (!set) this.listeners.set(id, set = new Set())
    set.add(fn)
    return () => { set.delete(fn) }
  }
  private set(id: string, patch: Partial<LocalBuild>) {
    this.states.set(id, { ...this.get(id), ...patch })
    this.listeners.get(id)?.forEach(fn => fn())
  }
  private alive(id: string) { if (this.deleted.has(id)) throw Error('App deleted') }
  private async save(id: string) {
    this.alive(id)
    const { build, ready, deferred } = this.get(id)
    await this.writeSelection(id, { build, ready, deferred })
  }
  private async writeSelection(id: string, saved: Saved) {
    this.alive(id)
    let writes = this.writes.get(id)
    if (!writes) this.writes.set(id, writes = new Set())
    const write = this.disk.write(appFolder(id) + '/current.json', encoder.encode(JSON.stringify(saved)))
    writes.add(write)
    try { await write } finally { writes.delete(write) }
  }
  private hydrate(id: string) {
    let load = this.loads.get(id)
    if (!load) {
      load = (async () => {
        const content = await this.disk.read(appFolder(id) + '/current.json')
        this.alive(id)
        if (!content) return
        const saved = JSON.parse(decoder.decode(content)) as Saved
        this.set(id, { ...saved, folder: saved.build ? this.disk.folder(buildFolder(id, saved.build)) : undefined })
      })()
      this.loads.set(id, load)
    }
    return load
  }
  async open(id: string) {
    await this.hydrate(id)
    this.alive(id)
    const pending = this.get(id).deferred
    if (this.get(id).ready) await this.activate(id)
    if (pending) {
      const downloading = this.update(id, pending, true)
      // A stored build can open while the update waits for a connection.
      if (this.get(id).folder) void downloading.catch(() => {})
      else await downloading
    }
    return this.get(id)
  }
  hold(id: string) {
    this.opened.set(id, (this.opened.get(id) ?? 0) + 1)
    return () => {
      const left = (this.opened.get(id) ?? 1) - 1
      if (left) this.opened.set(id, left)
      else this.opened.delete(id)
    }
  }
  failed(id: string) { if (!this.deleted.has(id)) this.set(id, { error: true }) }
  expectChange(id: string) { this.inside.add(id) }
  async activate(id: string) {
    const { ready } = this.get(id)
    if (!ready) return
    const next = { ...this.get(id), build: ready, ready: undefined }
    // Save the selection before announcing it to the view.
    await this.writeSelection(id, { build: ready })
    this.alive(id)
    this.set(id, { ...next, folder: this.disk.folder(buildFolder(id, ready)) })
  }
  async update(id: string, build: Build, opening: boolean): Promise<void> {
    await this.hydrate(id)
    this.alive(id)
    const flight = this.flights.get(id)
    if (flight) { await flight; return this.update(id, build, opening) }
    const { build: shown, ready, deferred } = this.get(id)
    if (shown === build.id) {
      // The Host went back to the build on the phone. What came after it was undone.
      if (ready || deferred) { this.set(id, { ready: undefined, deferred: undefined }); await this.save(id) }
      return
    }
    if (ready === build.id) return
    if (build.bytes > backgroundLimit && !opening && !this.opened.has(id)) {
      this.set(id, { deferred: build }); await this.save(id); return
    }
    const run = (async () => {
      try {
        this.set(id, { error: false })
        await download(this.disk, this.fetchFile, this.hash, id, build,
          (loaded, total) => this.set(id, { progress: { loaded, total } }), () => this.alive(id))
        this.set(id, { ready: build.id, deferred: undefined })
        await this.save(id)
        const askedInside = this.inside.delete(id)
        if (!this.get(id).build || !this.opened.has(id) || askedInside) await this.activate(id)
      } catch (error) {
        if (!this.deleted.has(id)) this.set(id, { error: true })
        throw error
      } finally { this.set(id, { progress: undefined }) }
    })()
    this.flights.set(id, run)
    try { await run } finally { this.flights.delete(id) }
  }
  async remove(id: string) {
    this.deleted.add(id)
    this.inside.delete(id)
    await this.loads.get(id)?.catch(() => {})
    await this.flights.get(id)?.catch(() => {})
    await Promise.allSettled(this.writes.get(id) ?? [])
    await this.disk.remove(appFolder(id))
    this.states.set(id, {})
    this.listeners.get(id)?.forEach(fn => fn())
  }
}
