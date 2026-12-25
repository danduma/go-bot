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
- inspect: id. Returns metadata, business data and applicationAvailable.
- publish: id, sourcePath pointing to a complete output directory inside projectPath. Requires index.html. Copies all ordinary files, preserving relative paths; applications are limited to 512 MiB and 4096 files. Publication makes a numbered build live and leaves business data/uploads alone. The same files give the same build. The Host keeps the last 10 builds, each with the project source (without node_modules and .git) and a copy of the data, so pages that are still open keep loading their own files. There is no rollback operation.
- export_app: id, sourcePath naming a new directory inside projectPath. Copies the deployed output without overwriting existing files. This is built output, not original source recovery.
- update: id and optional title/type/pinned. Directly saves metadata.
- read_data: id, optional dataPath. Returns {value,updatedAt}, or exports raw business JSON to a new file inside projectPath.
- write_data: id and value (JSON object), or dataPath pointing to a JSON file inside projectPath. Replaces the whole object and returns a small save receipt.
- import_asset: id, sourcePath. Explicitly saves a file inside projectPath as an independent runtime resource. Returns an asset ID; the Agent decides how it is used.
- assets: id, optional offset. Lists SDK runtime resources and processing state.
- export_asset: id, assetId, sourcePath. Copies the uploaded original to a new file inside projectPath.

Business data is a flexible JSON object, at most 2 MiB before internal compression. There are no field schemas or collection/record APIs. Later saves replace the object; omitted fields are removed, and {} clears it. Read existing data and preserve unrelated content. A failed load is not an empty document. Editing an exported file does not commit it: use write_data. The Agent tool remembers the revision from read_data/inspect and rejects a write if another writer changed the data. Read again and merge your changes before retrying; do not blindly retry an old JSON object. No revision argument is needed in the Agent tool.

## Browser SDK

- `await app.data.read()` → {value,updatedAt,revision}.
- `await app.data.write(value)` → committed snapshot. The SDK carries the last read revision. If data changed, preserve unsaved drafts, read current data and merge before retrying.
- `app.newId()` → portable UUID, including HTTP and WebView environments.
- `app.subscribe(listener)` → unsubscribe. Calls the listener once at the start and again whenever the data was saved elsewhere, by another device or the Agent. It passes {sequence,dataUpdatedAt}; call `app.data.read()` for the data. There is no polling and no interval. Keep editor drafts separate from refreshed data.

SDK uploads follow a fixed platform flow. The generated page owns its buttons and business meaning; SDK owns file selection, upload, storage and returned references. Uploads never change the application directory and never invoke an Agent by themselves.

```tsx
import {app, AppImage} from '@kami/apps'
const reference = await app.assets.pick({kind:'image'}) // image | video | file
if (reference) {
  const next = {...draft, cover:reference}
  setDraft(next)
  await app.data.write(next)
}
// Render the saved reference with <AppImage asset={data.cover} alt="Cover" />.
```

Cancellation returns null. A failed JSON save must not upload the file again: retain the returned reference and retry saving. Images allow up to 50 MiB; other files up to 200 MiB. These limits are separate from JSON and conversation attachment limits. Uploads may run for up to 15 minutes with progress/cancellation. Ordinary SDK requests have bounded timeouts.

`app.assets.url(reference,variant='original')` returns the current client's URL. Variants: original, thumbnail, playback. `get` reads upload metadata; `retry` retries media processing; `open` opens the viewer; `download` downloads/shares the original. AppImage/AppVideo/AppFile are optional React conveniences. Processing failure preserves the original. App resources need none of these SDK calls: normal `<img>`, `<video>`, CSS URLs and Three.js loaders use the app's own files.

Conversation uploads remain conversation attachments. They do not automatically become app files or SDK resources. The Agent follows the user's request when copying or processing them.

## Runtime scope

The SDK provides data, asset uploads/downloads and ordinary state subscription only. It cannot invoke Agents or schedule background tasks. An App has no originating conversation or Agent execution state of its own.

Apps run in sandboxed frames on Web/desktop and isolated WebViews on mobile, using the same files. Conversation cards are read-only and cannot upload or write data. Cards can appear in any conversation without binding the application to it. Host availability and the account volume determine persistence. There is no management page, candidate-build service, application history, backup subsystem, Agent-action subsystem or timed background refresh.
