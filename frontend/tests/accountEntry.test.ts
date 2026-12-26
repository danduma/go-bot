import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const src = fileURLToPath(new URL('../src', import.meta.url))

test('the web page can create an account, the desktop app only signs in', async () => {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-account-entry-'))
  try {
    await fs.writeFile(work + '/entry.tsx', `import { createElement as h } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AccountEntry } from '${src}/AccountEntry.tsx'
import { ChiefProvider } from '${src}/bots/ChiefContext.tsx'
import { ThemeProvider } from '${src}/layout/Theme.tsx'
import { LocaleProvider } from '${src}/locale.tsx'
import { setPlatform } from '${src}/platform.ts'
export function draw(desktop, saved) {
  setPlatform({ desktop, origin: () => 'https://kami.example' })
  return renderToStaticMarkup(h(LocaleProvider, null, h(ThemeProvider, null, h(ChiefProvider, null, h(AccountEntry, { saved, onOpen() {} })))))
}`)
    const modules = await fs.realpath(path.join(src, '../node_modules'))
    await build({
      configFile: false, logLevel: 'error', root: work, ssr: { noExternal: true },
      resolve: { alias: { 'react-dom': modules + '/react-dom', react: modules + '/react' } },
      build: { ssr: work + '/entry.tsx', outDir: work + '/dist', minify: false, rollupOptions: { output: { entryFileNames: 'entry.mjs' } } },
    })
    const { draw } = await import(pathToFileURL(work + '/dist/entry.mjs').href) as { draw(desktop: boolean, saved?: object): string }
    assert.match(draw(false), /Create an account/)
    const desktop = draw(true)
    assert.match(desktop, /Sign in to Kami/)
    assert.match(desktop, /current-password/)
    assert.doesNotMatch(desktop, /account-switch|Create an account/)
    // A saved account can still be left for another existing one.
    for (const app of [false, true]) assert.match(draw(app, { userId: 'alice', appAccess: 'key' }), /Use another account/)
  } finally { await fs.rm(work, { recursive: true, force: true }) }
})
