# Reviewed remote plugin market

Each account Host reads the latest publication's
[`catalog.json`](https://github.com/danduma/kami-plugins/releases/latest/download/catalog.json).
Controller only routes account requests to that Host. It never fetches or caches
market data. Business packages remain independent of Host/Controller images.

The Host fetches the catalog on startup and revalidates every five minutes with
ETag. The snapshot stays in memory. Client reads, refreshes, installation requests
and image requests never force a catalog download. Failed refreshes retain the
last valid snapshot; an initial failure reports `plugin_catalog_unavailable`.

## Complete publications

One maintainer publication creates one Release containing all plugin tarballs,
`assets.zip`, and a complete current `catalog.json`. Selecting one plugin rebuilds
that plugin and copies other packages/resources from the previous publication;
`all` prepares every plugin. A first complete publication must include all plugins.
The Release stays a draft until every attachment has uploaded, then becomes
public and latest. Failed drafts can be resumed without overwriting attachments.

Each plugin owns its display metadata in `plugin.json`. Already published package
versions are copied byte-for-byte rather than repacked using changed upstream
Skills. Code or functional metadata changes require a new plugin version. Older
Releases remain immutable but the current market directory needs only one entry
per plugin; it is not a historical-version lookup service.

## Display resources and installation

`assets.zip` groups icons and tutorial videos/posters under `<plugin-id>/<file>`.
Catalog entries reference the immutable Release archive through `assetsUrl`.
On the first declared resource request the Host downloads and safely extracts that
archive under `/tmp/kami/assets/plugins/<archive-url-hash>/`. Concurrent requests
share one download. The ZIP is discarded after extraction; obsolete bundles are
removed when the current market is read for assets. This is disposable container
cache, not account data, SQLite, Redis or a workspace. Cache loss simply causes a
new download. Failed extraction leaves no partial cache and may be retried.

Clients load `/assets/plugins/{id}/{file}?userId={account}`. Icons and tutorials
always use the latest market metadata, independently of the installed version;
there is no version query. The local files support HEAD, Range and conditional
requests. Controller forwards these unchanged. The account query routes requests;
it is not a Host token. A running Host is required, even before installation.

Installed versions are used to report available updates. Healthy installed code
keeps running when the directory changes. Startup checks the actual installation;
missing or broken packages are restored from the latest reviewed package while
retaining enablement on success. An old version never selects old display data or
an old download. Existing pre-batch directories can still be read during rollout.

Clients choose a reviewed plugin ID, never an arbitrary installation URL. Exact
npm versions, pinned Git sources and HTTPS archives remain supported. Local HTTP
is accepted only on loopback or `host.docker.internal` for development. Package
lifecycle script permissions come from the reviewed build policy, not the browser.
