import { AppCache, type AppStorage, type AppsChanged, type AppView } from '../../../frontend/src/apps/cache.ts'
import { appPath, type AppRequest } from '../../../frontend/src/apps/bridge.ts'
import type { AppMediaTransport } from '../../../frontend/src/apps/media.ts'
import type { AppLibrary } from './library.ts'
import type { Build } from './download.ts'
import { appBuildText } from './strings.ts'
import type { Language } from '../../../frontend/src/i18n/languages.cjs'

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
  async requestChange(id: string, text: string, send: (content: string) => Promise<unknown>, language: Language = 'en') {
    const request = text.trim()
    if (!request) return false
    const app = this.get(id).view?.app ?? this.list.rows?.find(row => row.id === id)
    const content = appBuildText(language, 'changeRequest') + '\n' + JSON.stringify({ app: id, title: app?.title ?? id }) + '\n\n' + request
    const waiting = this.builds.get(id).ready
    await send(content)
    if (this.isDeleted(id)) return true
    // A fast build can arrive while the message response is still in flight.
    if (this.builds.get(id).ready && this.builds.get(id).ready !== waiting) {
      await this.downloads.get(id)?.catch(() => {})
      await this.builds.activate(id).catch(() => this.builds.failed(id))
    } else this.builds.expectChange(id)
    return true
  }
  override async apps(again = false) {
    const rows = await super.apps(again)
    for (const row of rows) {
      if (row.published && (row.pinned || this.opened.has(row.id)) && row.build !== this.builds.get(row.id).build && row.build !== this.builds.get(row.id).ready)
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
