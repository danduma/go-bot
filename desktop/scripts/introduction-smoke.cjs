// A newcomer meets Kami: every screen, a first request as a draft, and never again unasked.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), out = path.join(root, 'test-results/introduction')
  await fs.mkdir(out, { recursive: true })
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist') })
  const browser = await chromium.launch({ headless: true, channel: 'chrome' })
  const errors = []
  let empty = true, page
  const shot = name => page.screenshot({ path: path.join(out, name + '.png') })
  async function open(options) {
    const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, locale: 'en-US', ...options })
    page = await context.newPage(); page.setDefaultTimeout(15000); page.on('pageerror', error => errors.push(error.message))
    // The fixture's main chat has a history; a new account's does not.
    if (empty) await page.route(/\/transcript(\?|$)/, async route => {
      const response = await route.fetch()
      await route.fulfill({ response, json: { ...await response.json(), events: [] } })
    })
    await page.goto(fixture.origin)
    await signIn(page)
    await page.locator('.rail-brand .bit-icon').waitFor({ state: 'attached' })
  }
  const intro = () => page.getByRole('dialog', { name: /^Meet (Kami|Luna)$/ })
  const next = () => intro().getByRole('button', { name: 'Continue', exact: true }).click()
  const fits = async name => {
    const over = await intro().evaluate(dialog => ({ wide: [dialog, ...dialog.querySelectorAll('.intro-scene')].some(box => box.scrollWidth > box.clientWidth), footer: dialog.querySelector('footer').getBoundingClientRect().bottom - innerHeight }))
    assert.ok(!over.wide && over.footer <= 1, name + ' fits the window')
  }
  const names = ['hello', 'design', 'manner', 'marketing', 'customers', 'trips', 'research', 'team', 'start']
  const titles = ['Hi, I’m Kami!', 'How should I look?', 'How should I talk to you?', 'I run your marketing', 'I reply to your customers', 'I help you book trips', 'I look into things', 'I bring a whole team', 'What shall we do first?']
  try {
    await open(); await intro().waitFor()
    const seen = new Set()
    for (const [index, title] of titles.entries()) {
      await intro().getByRole('heading', { name: title, exact: true }).waitFor()
      assert.equal(await intro().getByRole('progressbar').getAttribute('aria-valuenow'), String(index + 1))
      if (index === 4) { await page.waitForTimeout(120); await shot('morph') }
      await page.waitForTimeout(1500); await shot(names[index]); await fits(names[index])
      seen.add((await intro().locator('.intro-kami .bit-icon').getAttribute('data-look')).split('.')[0])
      if (names[index] === 'design') {
        await intro().getByRole('button', { name: 'Teal', exact: true }).click(); await intro().getByRole('button', { name: 'Shield', exact: true }).click()
        assert.match(await page.evaluate(() => localStorage.getItem('kami.chief')), /bit:shield\.dot\.sort\.teal/)
      }
      if (names[index] === 'hello') {
        const field = intro().getByRole('textbox', { name: 'Name', exact: true })
        assert.ok(await field.evaluate(node => node === document.activeElement), 'you can type a name at once')
        await field.fill(' Luna '); await intro().getByRole('heading', { name: 'Hi, I’m Luna!', exact: true }).waitFor(); await shot('named')
      }
      if (names[index] === 'manner') {
        await intro().getByRole('button', { name: 'Balanced', exact: true, pressed: true }).waitFor()
        await intro().getByRole('button', { name: 'Direct', exact: true }).click(); await intro().getByText('Tuesday: two meetings clash. I’d move the second.', { exact: true }).waitFor()
        await page.waitForTimeout(600); await shot('manner-direct')
      }
      if (index < titles.length - 1) ['hello', 'marketing', 'trips', 'team'].includes(names[index]) ? await page.keyboard.press('Enter') : await next()
      if (index === 1) { await intro().getByRole('button', { name: 'Back', exact: true }).click(); await intro().getByRole('heading', { name: titles[1], exact: true }).waitFor(); await next() }
    }
    assert.ok(seen.size >= 6, 'Kami took ' + seen.size + ' shapes')
    assert.ok(await intro().getByRole('button', { name: 'Let’s go', exact: true }).isDisabled())
    await intro().getByRole('button', { name: 'Plan a trip', exact: true }).click(); await page.waitForTimeout(700); await shot('chosen')
    await intro().getByRole('button', { name: 'Let’s go', exact: true }).click(); await intro().waitFor({ state: 'detached' })
    await page.waitForFunction(() => !localStorage.getItem('kami.chief').includes('unsent'))
    const { name, look, personality, introduced } = fixture.assistant
    assert.deepEqual({ name, look, personality, introduced }, { name: 'Luna', look: 'bit:shield.dot.sort.teal', personality: 'Be direct and brief. Start with the answer, skip the pleasantries, and tell me plainly when you disagree.', introduced: true })
    await page.getByText('Message Luna', { exact: true }).waitFor()
    await page.waitForFunction(() => [...document.querySelectorAll('textarea, [contenteditable=true]')].some(field => (field.value ?? field.textContent).includes('Help me plan a trip')))
    await page.waitForTimeout(300); await shot('draft')
    await page.reload(); await page.locator('.rail-brand .bit-icon').waitFor(); await page.waitForTimeout(1500); assert.equal(await intro().count(), 0, 'it greets once')
    await page.goto(fixture.origin + '/settings/companion'); await page.getByRole('button', { name: 'Meet Luna again', exact: true }).click(); await intro().waitFor()
    await page.keyboard.press('Escape'); await intro().waitFor({ state: 'detached' })
    await page.context().close()

    // Another device of the same account knows them already.
    await open(); await page.getByText('Message Luna', { exact: true }).waitFor(); await page.waitForTimeout(1200); assert.equal(await intro().count(), 0, 'one introduction for all devices')
    await page.locator('.rail-brand [data-look="bit:shield.dot.sort.teal"]').waitFor(); await page.context().close()

    // Skipping leaves everything as it is. What the user wrote stays a choice.
    Object.assign(fixture.assistant, { name: '', look: '', personality: 'Talk like a pirate.', introduced: false })
    await open({ viewport: { width: 375, height: 667 }, colorScheme: 'dark', reducedMotion: 'reduce' }); await intro().waitFor()
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark' })
    for (const [index, name] of names.entries()) { await page.waitForTimeout(150); await shot('narrow-' + name); await fits('narrow ' + name); if (index < names.length - 1) await next() }
    await intro().getByRole('button', { name: 'Skip', exact: true }).click(); await intro().waitFor({ state: 'detached' })
    await page.waitForFunction(() => !localStorage.getItem('kami.chief').includes('unsent')); assert.deepEqual([fixture.assistant.name, fixture.assistant.look, fixture.assistant.personality, fixture.assistant.introduced], ['', '', 'Talk like a pirate.', true]); await page.context().close()

    empty = false
    await open(); await page.waitForTimeout(1500); assert.equal(await intro().count(), 0, 'an account with a history is not interrupted')
    assert.deepEqual(errors, []); console.log('Newcomers meet Kami once and start with a draft.')
  } catch (error) { await shot('failure').catch(() => {}); throw error }
  finally { await browser.close(); await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
