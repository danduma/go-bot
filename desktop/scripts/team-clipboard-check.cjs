const assert = require('node:assert/strict')

async function verifyTeamClipboard(page, fixture, kind) {
  const composer = page.locator('[data-team-workspace]').getByRole('combobox', { name: 'Message', exact: true })
  const form = page.locator('.teams-composer'), draft = await composer.inputValue()
  const before = await form.locator('.teams-uploaded > span').count()
  const writes = () => fixture.records.filter(row => row.method === 'POST' && (row.path === '/v1/attachments' || /\/messages$/.test(row.path))).length
  const originalWrites = writes()
  const names = [kind + '-pasted.png', kind + '-pasted.txt']
  const intercepted = await composer.evaluate((input, names) => {
    const data = new DataTransfer()
    const png = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a9R0AAAAASUVORK5CYII='), c => c.charCodeAt(0))
    data.items.add(new File([png], names[0], { type: 'image/png' }))
    data.items.add(new File(['Clipboard notes'], names[1], { type: 'text/plain' }))
    const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: data })
    input.dispatchEvent(event)
    return event.defaultPrevented
  }, names)
  assert.equal(intercepted, true, kind + ': file paste is handled by the Team form')
  for (const name of names) await form.locator('.teams-uploaded').getByText(name, { exact: true }).waitFor()
  assert.equal(await form.locator('.teams-uploaded > span').count(), before + 2, kind + ': mixed clipboard files are not duplicated')
  assert.equal(await composer.inputValue(), draft, kind + ': file paste preserves the text draft')
  const textIntercepted = await composer.evaluate(input => {
    const data = new DataTransfer()
    data.setData('text/plain', 'Ordinary text paste')
    const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: data })
    input.dispatchEvent(event)
    return event.defaultPrevented
  })
  assert.equal(textIntercepted, false, kind + ': normal text paste is left to the browser')
  assert.equal(writes(), originalWrites, kind + ': pasting does not send or upload files')
  for (const name of names) await form.locator('.teams-uploaded > span').filter({ hasText: name }).getByRole('button', { name: 'Remove attachment', exact: true }).click()
  assert.equal(await form.locator('.teams-uploaded > span').count(), before)
}

module.exports = { verifyTeamClipboard }
