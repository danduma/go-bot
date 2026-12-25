# Kami Apps platform

Build an ordinary browser app in its projectPath under `/root/harness/workspaces/apps/`, using any suitable development tools and project layout. Keep its source project there for later editing. Publish a finished directory containing index.html and every file the app needs. Publishing copies that directory to account-local disk and serves it; publication neither compiles code nor installs dependencies. There is no required preview step, special manifest, checksum list, or application version. The Agent chooses how to check its work.

## Development environment

Host has shared dependencies under `/usr/share/kami/apps/node_modules`: React/ReactDOM 19.3.1, Three.js 0.187.0 (r187), Vite, TypeScript, corresponding type declarations, and @kami/apps. They are available through the ordinary ancestor node_modules in `/root/harness/workspaces/apps/`, so all App projects can import react, three and @kami/apps without installing them again. Vite/tsc binaries are on PATH. Declare project dependencies normally; local node_modules naturally overrides the shared installation. Other libraries can be installed with ordinary package tools. This is an available environment, not a required framework or template.

The deployed app runs under its own URL prefix. Produce relative asset URLs (for Vite, `vite build --base=./`) so modules, CSS, fonts, videos and model sidecars stay within the app. Include resources addressed by dynamically constructed paths with the build tool's normal copy/public-file mechanism. Runtime code cannot read the Host workspace or load external scripts.

Three.js uses normal imports: `import * as THREE from 'three'`, with optional `three/addons/...` modules such as OrbitControls or GLTFLoader. Models/textures/decoder files are normal app resources. Use the build tool to include them. Adapt canvas size to its container; limit device pixel ratio where appropriate. Pause animations when hidden and dispose renderers, geometries, materials and textures on unmount. Check WebGL availability and provide a useful fallback. Mobile pointer/touch controls must not rely on hover.

The Host injects the App runtime before application scripts. With a bundler, import `{app, AppImage, AppVideo, AppFile}` from `@kami/apps`; plain JavaScript can use `window.kami`. The React package is optional. Browser SDK calls are scoped by the enclosing client to the current App, not by page-supplied account/App identifiers.

## Agent tool

`app` takes operation plus fields. Tool output uses the ordinary Harness output-retention limits, with no separate small App cap.

- list: list all Apps.
- create: title, optional type. Returns independent projectPath; no conversation is bound. Types: dashboard, travel, shopping, reading, work, finance, health, game, other. Type affects the directory icon only.
- inspect: id. Returns metadata, records position and applicationAvailable.
- publish: id, sourcePath pointing to a complete output directory inside projectPath. Requires index.html. Copies all ordinary files, preserving relative paths; applications are limited to 512 MiB and 4096 files. Publication makes a numbered build live and leaves business data/uploads alone. The same files give the same build. The Host keeps the last 10 builds, each with the project source (without node_modules and .git) and a copy of the records, so pages that are still open keep loading their own files. There is no rollback operation.
- export_app: id, sourcePath naming a new ZIP file inside projectPath. Exports source, records and uploads without overwriting an existing file.
- update: id and optional title/type/pinned. Directly saves metadata.
- query: id, query and optional args. One read-only SQL statement against `records(collection,id,value,deleted,position,updated_at)`, limited to 5 seconds and 1,000 rows. Use bound parameters in args and filter `deleted=0` for live records.
- write: id and changes, an atomic batch of `{changeId,operation,collection,id,value}`. Operations are put, patch and delete; delete omits value. Reuse the same changeId only when retrying the same mutation. More than 20 deletions in one batch waits for the owner's approval in chat.
- import_asset: id, sourcePath. Explicitly saves a file inside projectPath as an independent runtime resource. Returns an asset ID; the Agent decides how it is used.
- assets: id, optional offset. Lists SDK runtime resources and processing state.
- export_asset: id, assetId, sourcePath. Copies the uploaded original to a new file inside projectPath.

Business data lives in named collections in one SQLite file per app. Each record has `{collection,id,value,deleted,position,updatedAt}`; value holds the app's fields. Put and patch merge supplied fields, preserving unrelated fields; deletion wins over later edits to the same ID. Limits are 256 KiB per record and 100 MiB per app. Publishing leaves records and uploads alone. A failed read is not an empty collection.

## Browser SDK

```tsx
const items = app.records.collection<{title:string;done:boolean}>('items')
const added = await items.put({title:'Passport',done:false})
await items.patch(added.id, {done:true})
const stop = items.watch({limit:100}, rows => setItems(rows), error => setError(error.message))
// Call stop on unmount. Each row has id and value; keep editor drafts separate.
```

- `collection(name).put(value, id?)` returns the saved record; omitted id generates a UUID.
- `patch(id, fields)`, `get(id)`, `list(options?)` and `delete(id)` return records. A missing get or patch fails; list excludes deleted records.
- `list`/`watch` options: where (field equality or comparison), orderBy (field or -field), limit (up to 1,000), offset. Watch calls the listener initially and on changes without polling; its third argument handles read errors.
- `app.records.write(changes, chat?)` writes a batch; supply chat for batches of more than 20 deletions, which require approval. `collections()` lists collection names.
- `app.records.status()` and `watchStatus(listener,onError?)` expose pending changes, sync error and approval. Saves first persist the local outbox outside the page, surviving closure. Kami shows pending sync and Host refusals outside the page, with Retry. Do not report local acknowledgement as completed Host sync.
- `app.newId()` returns a portable UUID, including HTTP and WebView environments.
- `app.subscribe(listener)` announces build/data position changes as `{sequence,dataUpdatedAt}`. Use collection watch for records.

SDK uploads follow a fixed platform flow. The generated page owns its buttons and business meaning; SDK owns file selection, upload, storage and returned references. Uploads never change the application directory and never invoke an Agent by themselves.

```tsx
import {app, AppImage} from '@kami/apps'
const reference = await app.assets.pick({kind:'image'}) // image | video | file
if (reference) {
  const next = {cover:reference}
  setDraft(next)
  await app.records.collection('settings').put(next, 'main')
}
// Render the saved reference with <AppImage asset={data.cover} alt="Cover" />.
```

Cancellation returns null. A failed record save must not upload the file again: retain the returned reference and retry saving. Images allow up to 50 MiB; other files up to 200 MiB. These limits are separate from record and conversation attachment limits. Uploads may run for up to 15 minutes with progress/cancellation. Ordinary SDK requests have bounded timeouts.

`app.assets.url(reference,variant='original')` returns the current client's URL. Variants: original, thumbnail, playback. `get` reads upload metadata; `retry` retries media processing; `open` opens the viewer; `download` downloads/shares the original. AppImage/AppVideo/AppFile are optional React conveniences. Processing failure preserves the original. App resources need none of these SDK calls: normal `<img>`, `<video>`, CSS URLs and Three.js loaders use the app's own files.

Conversation uploads remain conversation attachments. They do not automatically become app files or SDK resources. The Agent follows the user's request when copying or processing them.

## Runtime scope

The SDK provides records, asset uploads/downloads and ordinary state subscription only. It cannot invoke Agents or schedule background tasks. An App has no originating conversation or Agent execution state of its own.

Apps run in sandboxed frames on Web/desktop and isolated WebViews on mobile, using the same files. Conversation cards are read-only and cannot upload or write data. Cards can appear in any conversation without binding the application to it. Host availability and the account volume determine persistence. There is no management page, candidate-build service, application history, backup subsystem, Agent-action subsystem or timed background refresh.
