// A newcomer meets Kami: every screen, the first actions in the chat, and never again unasked.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')
const languages = require('../../frontend/src/i18n/languages.json')

async function run() {
  const root = path.resolve(__dirname, '../..'), out = path.join(root, 'test-results/introduction')
  await fs.mkdir(out, { recursive: true })
  const field = (id, label, more) => ({ id, label, ...more })
  const mailbox = (id, name, port) => ({ id, name, category: 'Mail, calendar and files', about: 'Incoming mail from any provider that offers IMAP', methods: ['token'], readOnly: true, steps: ['Enter your username, which is often your full address. If your provider uses two-step sign-in, create an app password and enter that one.'], sources: [{ id: 'mail', name: 'Mail' }],
    fields: [field('host', 'Mail server', { placeholder: id + '.example.com' }), field('port', 'Port', { default: port, placeholder: port }), field('username', 'Username', { placeholder: 'you@example.com' }), field('password', 'Password or app password', { secret: true })] })
  const app = (id, name) => ({ id, name, category: 'Mail, calendar and files', about: 'Files and folders', methods: ['app'], fields: [field('clientId', 'Client ID')], steps: [], sources: [] })
  const services = [app('google', 'Google'), app('microsoft', 'Microsoft 365'), app('dropbox', 'Dropbox'), mailbox('imap', 'IMAP mail', '993'), mailbox('pop3', 'POP3 mail', '995')]
  const connections = [], changes = []
  // Answers like the Host: a mailbox takes no access or shell, and a wrong password is refused.
  function connectors(method, at, input) {
    if (method === 'GET') return [200, { services, redirect: 'http://localhost:47215/callback', connections }]
    changes.push(input)
    if (input.access || input.shell) return [400, { error: 'invalid_connection_request', message: 'read only' }]
    if (method === 'POST') {
      if (input.values.password === 'wrong') return [400, { error: 'invalid_connection_request', message: 'the mail server refused the sign-in' }]
      const { password, ...values } = input.values
      const connection = { id: 'mail-1', service: input.service, method: 'token', name: services.find(row => row.id === input.service).name, account: values.username + ' on ' + values.host, values, access: 'read', index: ['mail'], shell: false, status: 'connected', indexed: [{ source: 'mail', items: 0 }] }
      connections.push(connection); return [200, connection]
    }
    Object.assign(connections[0].values, input.values); return [200, connections[0]]
  }
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist'), newcomer: true, connectors })
  const browser = await chromium.launch({ headless: true, channel: 'chrome' })
  const errors = []
  let page
  const shot = name => page.screenshot({ path: path.join(out, name + '.png') })
  async function open(options) {
    const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, locale: 'en-US', ...options })
    page = await context.newPage(); page.setDefaultTimeout(15000); page.on('pageerror', error => errors.push(error.message))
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
  const box = () => page.locator('.composer textarea'), actions = () => page.getByRole('group', { name: 'What shall we do first?', exact: true })
  const act = name => actions().getByRole('button', { name, exact: true })
  // The language is in Settings, and only there once somebody is signed in.
  const speak = async id => {
    await page.goto(fixture.origin + '/settings/language'); await page.locator('.language-settings select').selectOption(id)
    await page.waitForFunction(id => document.documentElement.lang === id, id); await page.goto(fixture.origin); await page.locator('.first-actions').waitFor()
  }
  const drafted = async text => { await page.waitForFunction(text => document.querySelector('.composer textarea')?.value === text, text); assert.ok(await box().evaluate(node => node === document.activeElement)) }
  const names = ['hello', 'design', 'manner', 'topics', 'goals', 'memory', 'apps', 'team', 'start']
  const titles = ['Hi, I’m Kami!', 'How should I look?', 'How should I talk to you?', 'I keep things in topics', 'I keep your goals moving', 'I remember what you like', 'I build apps for you', 'I bring a whole team', 'What shall we do first?']
  try {
    await open(); await intro().waitFor()
    const seen = new Set()
    // The chat behind it offers what to do first, so the first meeting does not ask.
    for (const [index, title] of titles.slice(0, -1).entries()) {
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
      if (names[index] !== 'team') ['hello', 'topics', 'memory'].includes(names[index]) ? await page.keyboard.press('Enter') : await next()
      if (index === 1) { await intro().getByRole('button', { name: 'Back', exact: true }).click(); await intro().getByRole('heading', { name: titles[1], exact: true }).waitFor(); await next() }
    }
    assert.ok(seen.size >= 6, 'Kami took ' + seen.size + ' shapes')
    await intro().getByRole('button', { name: 'Let’s go', exact: true }).click(); await intro().waitFor({ state: 'detached' })
    await page.waitForFunction(() => !localStorage.getItem('kami.chief').includes('unsent'))
    const { name, look, personality, introduced } = fixture.assistant
    assert.deepEqual({ name, look, personality, introduced }, { name: 'Luna', look: 'bit:shield.dot.sort.teal', personality: 'Be direct and brief. Start with the answer, skip the pleasantries, and tell me plainly when you disagree.', introduced: true })
    // The long greeting that this Host stored gives way to the short one.
    const greeting = () => page.locator('.assistant-message')
    await greeting().getByText('Hi, I\'m Luna, and it\'s lovely to meet you!', { exact: true }).waitFor()
    assert.equal((await greeting().locator('.message-blocks').innerText()).trim(), 'Hi, I\'m Luna, and it\'s lovely to meet you!')
    assert.deepEqual(await actions().getByRole('button').allInnerTexts(), ['Connect email', 'Build me an app', 'Set a goal', 'Learn my preferences'])
    await page.waitForTimeout(600); await shot('first-chat')
    const goal = 'Help me set a goal and track it. Ask me what I want to achieve and by when.', learn = 'Learn my preferences. Ask me a few questions and remember the answers.', build = 'Help me build a small app for myself. Ask me what it should do.'
    await act('Set a goal').click(); assert.equal(await box().inputValue(), goal)
    await act('Learn my preferences').click(); assert.equal(await box().inputValue(), learn, 'one suggestion replaces another')
    await box().fill('My own words'); await act('Set a goal').click(); assert.equal(await box().inputValue(), 'My own words\n\n' + goal)
    assert.ok(await box().evaluate(node => node === document.activeElement)); await box().fill('For the main chat')

    // An app is asked for in Development. If that topic cannot be opened, Kami says so and the main chat does not get the draft.
    const at = () => new URL(page.url()).pathname, development = () => fixture.topics.find(topic => topic.slug === 'development')
    const askForApp = async () => { await page.getByRole('button', { name: 'Apps', exact: true }).click(); await page.getByRole('button', { name: 'Ask Luna for an app', exact: true }).click() }
    fixture.topicsFail = true; await act('Build me an app').click()
    const failed = page.getByRole('alert').filter({ hasText: 'Could not open the Development topic. Try again.' }); await failed.waitFor()
    assert.equal(at(), '/'); assert.equal(await box().inputValue(), 'For the main chat'); await shot('development-failed')
    fixture.topicsFail = false; await failed.getByRole('button', { name: 'Retry', exact: true }).click(); await drafted(build)
    assert.equal(at(), '/chat/' + development().sessionId); await failed.waitFor({ state: 'detached' }); await page.waitForTimeout(300); await shot('development-draft')
    // From Apps too, with All or another topic chosen. An untouched request is replaced, and the user's own words stay.
    await askForApp(); await drafted('Make me an app that '); assert.equal(at(), '/chat/' + development().sessionId)
    await box().fill('A half-written thought')
    fixture.topics.push({ slug: 'work', title: 'Work', sessionId: '30000000-0000-4000-8000-000000000003', path: '', archived: false, duties: [] }); await page.goto(fixture.origin + '/apps')
    await page.getByRole('group', { name: 'Show the apps of a topic' }).getByRole('button', { name: 'Work', exact: true }).click(); await shot('apps-page')
    await page.getByRole('button', { name: 'Ask Luna for an app', exact: true }).click(); await drafted('A half-written thought\n\nMake me an app that '); assert.equal(at(), '/chat/' + development().sessionId)
    // A topic that was put away comes back with its chat.
    await box().fill(''); development().archived = true; await page.goto(fixture.origin + '/apps')
    await page.getByRole('button', { name: 'Ask Luna for an app', exact: true }).click(); await drafted('Make me an app that ')
    assert.equal(development().archived, false); assert.equal(fixture.topics.length, 2); assert.equal(at(), '/chat/' + development().sessionId); await box().fill('')
    await page.goto(fixture.origin); await actions().waitFor(); assert.equal(await box().inputValue(), 'For the main chat'); await box().fill('')
    assert.equal(fixture.records.filter(row => row.path.endsWith('/messages')).length, 0, 'nothing was sent')

    // Settings has the language and the phone at the front; the header and the account menu have no picker.
    assert.equal(await page.locator('.language-picker').count(), 0); await page.getByRole('button', { name: 'Account actions', exact: true }).click(); assert.equal(await page.locator('.language-picker').count(), 0); await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Settings', exact: true }).click(); const tabs = page.locator('.settings-nav')
    assert.deepEqual((await tabs.getByRole('button').allInnerTexts()).slice(0, 3).map(text => text.trim()), ['Models', 'Language', 'Connect phone'])
    await tabs.getByRole('button', { name: 'Language', exact: true }).click(); await page.getByLabel('Language', { exact: true }).selectOption('de'); await page.getByRole('heading', { name: 'Sprache', exact: true }).waitFor()
    await page.reload(); await page.getByRole('heading', { name: 'Sprache', exact: true }).waitFor(); await page.getByLabel('Sprache', { exact: true }).selectOption('en'); await page.getByRole('heading', { name: 'Language', exact: true }).waitFor(); await shot('language')
    await page.getByRole('button', { name: 'Back to chats', exact: true }).click(); await actions().waitFor()

    // Mail leads to the mailboxes alone, and needs no model.
    await act('Connect email').click(); await page.getByRole('heading', { name: 'Connect your email', exact: true }).waitFor()
    assert.equal(new URL(page.url()).pathname + new URL(page.url()).search, '/settings/connections?for=mail')
    await page.getByRole('button', { name: 'Set up Gmail', exact: true }).waitFor()
    assert.deepEqual(await page.locator('.provider-row h3').allInnerTexts(), ['Gmail', 'Outlook', 'IMAP mail', 'POP3 mail'])
    await page.waitForTimeout(300); await shot('mail')
    await page.getByRole('button', { name: 'Set up POP3 mail', exact: true }).click(); assert.equal(await page.getByLabel('Port', { exact: true }).inputValue(), '995')
    await page.getByRole('button', { name: 'Set up IMAP mail', exact: true }).click(); assert.equal(await page.getByLabel('Port', { exact: true }).inputValue(), '993')
    await page.getByText('Kami can only read this mail. It cannot send, change or delete any.', { exact: true }).waitFor(); assert.equal(await page.getByLabel('What Kami may do').count(), 0)
    await page.getByLabel('Mail server', { exact: true }).fill('imap.example.com'); await page.getByLabel('Username', { exact: true }).fill('me@example.com'); await page.getByLabel('Password or app password', { exact: true }).fill('wrong')
    await shot('mail-form'); await page.getByRole('button', { name: 'Connect', exact: true }).click(); await page.getByText(/mail server refused the sign-in/i).waitFor()
    await page.getByLabel('Password or app password', { exact: true }).fill('right'); await page.getByRole('button', { name: 'Connect', exact: true }).click()
    await page.getByText(/me@example\.com on imap\.example\.com/).waitFor()
    assert.deepEqual(changes.at(-1), { service: 'imap', method: 'token', values: { host: 'imap.example.com', username: 'me@example.com', password: 'right' } })
    await page.getByRole('button', { name: 'Edit IMAP mail', exact: true }).click(); await page.getByText('Keep searchable', { exact: true }).waitFor()
    assert.equal(await page.getByText('Share with command-line tools').count() + await page.getByLabel('What Kami may do').count(), 0); await shot('mail-connected')
    await page.getByRole('button', { name: 'Show all connections', exact: true }).click(); await page.getByRole('button', { name: 'Set up Dropbox', exact: true }).waitFor(); assert.equal(new URL(page.url()).search, '')
    await page.getByRole('button', { name: 'Back to chats', exact: true }).click(); await actions().waitFor()

    await page.reload(); await actions().waitFor(); await page.waitForTimeout(1500); assert.equal(await intro().count(), 0, 'it greets once')
    // Met again, Kami asks what to do, and the choice becomes a draft: for an app in Development, otherwise in the main chat.
    await page.goto(fixture.origin + '/settings/companion'); await page.getByRole('button', { name: 'Meet Luna again', exact: true }).click(); await intro().waitFor()
    for (let index = 1; index < titles.length; index++) await next()
    await intro().getByRole('heading', { name: titles.at(-1), exact: true }).waitFor(); await page.waitForTimeout(1000); await shot('start')
    assert.ok(await intro().getByRole('button', { name: 'Let’s go', exact: true }).isDisabled())
    await intro().getByRole('button', { name: 'Build me an app', exact: true }).click(); await page.waitForTimeout(700); await shot('chosen')
    await intro().getByRole('button', { name: 'Let’s go', exact: true }).click(); await intro().waitFor({ state: 'detached' })
    await drafted(build); assert.equal(at(), '/chat/' + development().sessionId); await page.waitForTimeout(300); await shot('draft'); await box().fill('')
    await page.goto(fixture.origin + '/settings/companion'); await page.getByRole('button', { name: 'Meet Luna again', exact: true }).click(); await intro().waitFor()
    for (let index = 1; index < titles.length; index++) await next()
    await intro().getByRole('button', { name: 'Set a goal', exact: true }).click(); await intro().getByRole('button', { name: 'Let’s go', exact: true }).click(); await drafted(goal); assert.equal(at(), '/chat/' + fixture.id); await box().fill('')
    await page.goto(fixture.origin + '/settings/companion'); await page.getByRole('button', { name: 'Meet Luna again', exact: true }).click(); await intro().waitFor()
    await page.keyboard.press('Escape'); await intro().waitFor({ state: 'detached' })
    await page.context().close()

    // Another device of the same account knows them already.
    await open(); await actions().waitFor(); await page.waitForTimeout(1200); assert.equal(await intro().count(), 0, 'one introduction for all devices')
    await page.locator('.rail-brand [data-look="bit:shield.dot.sort.teal"]').waitFor(); await page.context().close()

    // Skipping leaves everything as it is. What the user wrote stays a choice.
    Object.assign(fixture.assistant, { name: '', look: '', personality: 'Talk like a pirate.', introduced: false })
    await open({ viewport: { width: 375, height: 667 }, colorScheme: 'dark', reducedMotion: 'reduce' }); await intro().waitFor()
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark' })
    for (const name of names.slice(0, -1)) { await page.waitForTimeout(150); await shot('narrow-' + name); await fits('narrow ' + name); if (name !== 'team') await next() }
    await intro().getByRole('button', { name: 'Skip', exact: true }).click(); await intro().waitFor({ state: 'detached' })
    await page.waitForFunction(() => !localStorage.getItem('kami.chief').includes('unsent')); assert.deepEqual([fixture.assistant.name, fixture.assistant.look, fixture.assistant.personality, fixture.assistant.introduced], ['', '', 'Talk like a pirate.', true])
    await act('Connect email').waitFor(); await page.waitForTimeout(300); await shot('narrow-first-chat')
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('.first-actions button')].every(item => item.scrollWidth <= item.clientWidth)), 'the actions fit a phone')
    // Every language says it in one line of its own, and its actions fit.
    const said = new Set()
    for (const { id } of languages) {
      await speak(id); await page.waitForTimeout(80)
      said.add(await page.locator('.assistant-message .message-blocks').innerText())
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('.first-actions button')].every(item => item.scrollWidth <= item.clientWidth)), id + ': the actions fit a phone')
      await shot('narrow-first-chat-' + id)
    }
    assert.equal(said.size, languages.length)
    // Every screen of the introduction fits a phone in every language, and so do the first tabs of Settings.
    const fitsIn = async id => {
      const context = await browser.newContext({ viewport: { width: 375, height: 667 }, locale: id, reducedMotion: 'reduce' }), view = await context.newPage()
      view.setDefaultTimeout(15000); view.on('pageerror', error => errors.push(error.message))
      await view.goto(fixture.origin); await signIn(view); await view.locator('.first-actions').waitFor()
      await view.goto(fixture.origin + '/settings/companion'); await view.locator('.settings-nav button[aria-current]').waitFor(); assert.equal(await view.evaluate(() => document.documentElement.lang), id)
      const phone = await view.locator('.settings-nav').evaluate(nav => { nav.scrollLeft = 0; return nav.children[2].getBoundingClientRect().right - innerWidth }); assert.ok(phone <= 0, id + ': Connect phone is in view')
      await view.locator('.text-button:has(.lucide-play)').click(); const dialog = view.locator('dialog.intro'); await dialog.waitFor()
      for (const name of names) {
        await view.waitForTimeout(60); await view.screenshot({ path: path.join(out, 'narrow-' + name + '-' + id + '.png') })
        const over = await dialog.evaluate(node => [node, ...node.querySelectorAll('.intro-scene')].some(box => box.scrollWidth > box.clientWidth) || node.querySelector('footer').getBoundingClientRect().bottom - innerHeight > 1); assert.ok(!over, id + ': ' + name + ' fits a phone')
        if (name !== 'start') await dialog.locator('.intro-next').click()
      }
      await context.close()
    }
    for (let at = 0; at < languages.length; at += 3) await Promise.all(languages.slice(at, at + 3).map(({ id }) => fitsIn(id)))
    await speak('en')
    // Whoever comes back to the unused chat reads the reminder once, with the same actions, until they used Kami.
    const greeted = () => page.getByText('Hi, I\'m Kami, and it\'s lovely to meet you!', { exact: true }), reminded = () => page.getByText(/^Whenever you're ready, just say hello\./)
    const back = () => page.evaluate(async () => { for (const hidden of [true, false]) { Object.defineProperty(document, 'hidden', { configurable: true, value: hidden }); document.dispatchEvent(new Event('visibilitychange')); await new Promise(done => setTimeout(done, 100)) } })
    await greeted().waitFor(); fixture.assistant.reminder = true; await back(); await reminded().waitFor()
    assert.equal(await page.locator('.assistant-message').count(), 1); assert.equal(await greeted().count(), 0); assert.equal(await actions().getByRole('button').count(), 4)
    await page.reload(); await reminded().waitFor(); assert.equal(await page.locator('.assistant-message').count(), 1); await shot('narrow-reminder')
    fixture.assistant.reminder = false; await page.reload(); await greeted().waitFor(); await page.waitForTimeout(300); assert.equal(await reminded().count(), 0)
    fixture.assistant.reminder = true; await page.reload(); await reminded().waitFor()
    // The conversation takes the place of the actions.
    await act('Learn my preferences').click(); await box().press('Enter'); await page.getByText('Streaming reply received.', { exact: true }).waitFor(); assert.equal(await actions().count(), 0)
    await page.getByText('Hi, I\'m Kami, and it\'s lovely to meet you!', { exact: true }).waitFor(); await page.context().close()

    Object.assign(fixture.assistant, { introduced: false })
    await open(); await page.getByText('Streaming reply received.', { exact: true }).waitFor(); await page.waitForTimeout(1500); assert.equal(await intro().count() + await actions().count(), 0, 'an account with a history is not interrupted')
    assert.deepEqual(errors, []); console.log('Newcomers meet Kami once and start from the greeting: a draft in the main chat or in Development, or a mailbox.')
  } catch (error) { await shot('failure').catch(() => {}); throw error }
  finally { await browser.close(); await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
