// Opt-in SDK fixture check: install frontend and build/apps dependencies, then
// node --test frontend/tests/appFixturesTypes.cjs
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { mkdtempSync, writeFileSync, rmSync } = require('node:fs')
const { homedir } = require('node:os')
const { join, resolve } = require('node:path')
const { test } = require('node:test')

test('active app fixtures typecheck against the shipped records SDK', () => {
  const root = resolve(__dirname, '../..')
  const work = mkdtempSync(join(homedir(), 'kami-app3-types-'))
  const deps = resolve(root, 'build/apps/node_modules')
  try {
    writeFileSync(join(work, 'assets.d.ts'), 'declare module "*.png"; declare module "*.mp4"; declare module "*.txt"; declare module "*.css";')
    writeFileSync(join(work, 'tsconfig.json'), JSON.stringify({
      compilerOptions: {
        noEmit: true, strict: true, skipLibCheck: true, target: 'ES2022', module: 'ESNext',
        moduleResolution: 'bundler', jsx: 'react', allowSyntheticDefaultImports: true,
        paths: {
          '@kami/apps': [resolve(root, 'build/apps/sdk/index.d.ts')],
          '@kami/apps/ui': [resolve(root, 'build/apps/sdk/ui/index.d.ts')],
          react: [deps + '/@types/react/index.d.ts'],
          'react-dom/client': [deps + '/@types/react-dom/client.d.ts'],
          three: [deps + '/@types/three/index.d.ts'],
          'three/addons/*': [deps + '/@types/three/examples/jsm/*'],
        },
      },
      files: ['assets.d.ts', ...['checklist.tsx', 'media.tsx', 'application/src/main.tsx'].map(name => resolve(root, 'internal/apps/testdata', name)), resolve(root, 'frontend/tests/fixtures/appControls.tsx')],
    }))
    let output = ''
    try { execFileSync(resolve(root, 'frontend/node_modules/.bin/tsc'), ['-p', join(work, 'tsconfig.json')], { encoding: 'utf8', stdio: 'pipe' }) }
    catch (error) { output = String(error.stdout) + String(error.stderr) }
    assert.equal(output, '', output)
  } finally { rmSync(work, { recursive: true, force: true }) }
})
