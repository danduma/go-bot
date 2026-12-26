import { AppCache, type AppStorage, type AppsChanged, type AppView } from '../../../frontend/src/apps/cache.ts'
import { appPath, type AppRequest, type AppRow } from '../../../frontend/src/apps/bridge.ts'
import type { AppMediaTransport } from '../../../frontend/src/apps/media.ts'
import type { AppLibrary } from './library.ts'
import type { Build } from './download.ts'

/** Keep the existing record bridge, but use complete native build folders for full opens. */
export class MobileAppCache extends AppCache {
  readonly builds: AppLibrary
  private remote: AppRequest
  private opened = new Set<string>()
  private downloads = new Map<string, Promise<void>>()
  constructor(network: AppRequest, storage: AppStorage, builds: AppLibrary, media?: AppMediaTransport) {
    super(network, {
      ...storage,
      async remove(id) {
        await storage.remove(id)
        await builds.remove(id)
      },
    }, media)
    this.remote = network; this.builds = builds
  }
  private fetchBuild(id: string, opening: boolean, build?: string) {
    const previous = this.downloads.get(id) ?? Promise.resolve()
    const run = previous.catch(() => {}).then(async () => {
      if (this.isDeleted(id)) return
      const manifest = await this.remote<Build>(appPath(id) + '/builds/' + (build ? encodeURIComponent(build) : 'current'))
      if (!this.isDeleted(id)) await this.builds.update(id, manifest, opening)
    })
    void run.catch(() => this.builds.failed(id))
    this.downloads.set(id, run)
    void run.finally(() => { if (this.downloads.get(id) === run) this.downloads.delete(id) }).catch(() => {})
    return run
  }
  /** Asks for a change in the app's own chat, which knows the app. */
  async requestChange(id: string, text: string, send: (content: string, chat: string) => Promise<unknown>) {
    const request = text.trim()
    if (!request) return false
    const chat = this.list.rows?.find(row => row.id === id)?.chat ?? this.get(id).view?.app.chat
    if (!chat) throw Error('App chat unavailable')
    const waiting = this.builds.get(id).ready
    await send(request, chat)
    if (this.isDeleted(id)) return true
    // A fast build can arrive while the message response is still in flight.
    if (this.builds.get(id).ready && this.builds.get(id).ready !== waiting) {
      await this.downloads.get(id)?.catch(() => {})
      await this.builds.activate(id).catch(() => this.builds.failed(id))
    } else this.builds.expectChange(id)
    return true
  }
  override async undo(seen: AppRow) {
    const app = await super.undo(seen)
    // It is undone on the Host. Without a connection the phone follows with the next one.
    try {
      await this.fetchBuild(app.id, true, app.build)
      if (this.builds.get(app.id).ready === app.build) await this.builds.activate(app.id)
    } catch { this.builds.failed(app.id) }
    return app
  }
  override async apps(again = false) {
    const rows = await super.apps(again)
    for (const row of rows) {
      const { build, ready } = this.builds.get(row.id)
      if (row.published && (row.pinned || this.opened.has(row.id)) && row.build !== (ready ?? build))
        void this.fetchBuild(row.id, false, row.build).catch(() => {})
    }
    return rows
  }
  override changed(data: unknown) {
    const event = data as AppsChanged
    super.changed(data)
    if (event.app && !event.deleted && event.build && (this.opened.has(event.app) || this.list.rows?.some(row => row.id === event.app && row.pinned)))
      void this.fetchBuild(event.app, false, event.build).catch(() => {})
  }
  override async visit(id: string) {
    this.opened.add(id)
    const local = await this.builds.open(id)
    // A stored app opens immediately, including after restart in airplane mode.
    if (local.folder) { void super.ensure(id).catch(() => {}); return }
    await Promise.all([super.visit(id), this.fetchBuild(id, true)])
  }
  override async refresh(id: string): Promise<AppView> {
    const view = await super.refresh(id)
    if (view.app.published && (view.app.pinned || this.opened.has(id)))
      void this.fetchBuild(id, false, view.app.build).catch(() => {})
    return view
  }
}
