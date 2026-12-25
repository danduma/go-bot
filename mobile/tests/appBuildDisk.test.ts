import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFile } from 'node:fs/promises'
import ts from 'typescript'

// Native Expo classes cannot execute in Node. Check their installed async
// contract against the adapter so completing a download means its files exist.
test('the build disk waits for installed Expo async writes and moves', async () => {
  const installed = await readFile(new URL('../node_modules/expo-file-system/src/internal/NativeFileSystem.types.ts', import.meta.url), 'utf8')
  for (const method of ['write', 'move'])
    assert.match(installed, new RegExp('\\b' + method + '\\([^;]+: Promise<void>;'))
  const text = await readFile(new URL('../src/appStorage.ts', import.meta.url), 'utf8')
  const source = ts.createSourceFile('appStorage.ts', text, ts.ScriptTarget.Latest, true)
  const adapter = source.statements.find(node => ts.isFunctionDeclaration(node) && node.name?.text === 'mobileBuildDisk')!
  let operations = 0
  function visit(node: ts.Node) {
    if (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression)
      && ['write', 'move'].includes(node.expression.name.text)) {
      operations++
      assert.ok(ts.isAwaitExpression(node.parent), node.expression.getText(source) + ' must finish before disk.write resolves')
    }
    ts.forEachChild(node, visit)
  }
  visit(adapter)
  assert.equal(operations, 2)
})

test('the records disk waits for Expo writes, backup copies and moves, outside page and build storage', async () => {
  const text = await readFile(new URL('../src/appStorage.ts', import.meta.url), 'utf8')
  const source = ts.createSourceFile('appStorage.ts', text, ts.ScriptTarget.Latest, true)
  const adapter = source.statements.find(node => ts.isFunctionDeclaration(node) && node.name?.text === 'mobileRecordDisk')!
  assert.ok(adapter)
  assert.match(adapter.getText(source), /'app-records', sha256\(account\)/)
  let operations = 0
  function visit(node: ts.Node) {
    if (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression)
      && ['write', 'copy', 'move'].includes(node.expression.name.text)) {
      operations++
      assert.ok(ts.isAwaitExpression(node.parent), node.expression.getText(source) + ' must finish before the page is acknowledged')
    }
    ts.forEachChild(node, visit)
  }
  visit(adapter)
  assert.equal(operations, 3)
})
