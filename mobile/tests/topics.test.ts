import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { noticeTarget } from '../src/agents/notices.ts'
import { placeKeys } from '../src/markdownSource.ts'
import { ChatEnd, nearEnd } from '../src/topics/chatEnd.ts'
import { tagNodes } from '../src/topics/mentionNodes.ts'
import { updatedText } from '../src/topics/updatedText.ts'
import { languages } from '../../frontend/src/i18n/languages.cjs'
import { mentionable } from '../../frontend/src/chat/mentions.ts'

test('a notification of the closed app leads to the message it announced', () => {
  assert.deepEqual(noticeTarget('chat:main#msg-7#212'), { chat: 'main', message: 'msg-7', seq: 212 })
  assert.deepEqual(noticeTarget('chat:main#turn-end/9#212'), { chat: 'main', message: 'turn-end/9', seq: 212 })
  assert.deepEqual(noticeTarget('chat:main'), { chat: 'main' })
  assert.deepEqual(noticeTarget('chat:main#'), undefined)
  // The app reads the key as Android writes it. A chat still has one notification, so its tag has no message.
  const kotlin = readFileSync(new URL('../modules/turn-notifier/android/src/main/java/com/kami/notify/Notifications.kt', import.meta.url), 'utf8')
  assert.match(kotlin, /putExtra\(EXTRA, if \(message == null\) key else "\$key#\$message"\)/)
  assert.match(kotlin, /val key = "chat:\$session"/)
  assert.match(kotlin, /notify\(key, 1, notification\)/)
  // The message is named with its place in the chat, by which the app finds it on an older page.
  const worker = readFileSync(new URL('../modules/turn-notifier/android/src/main/java/com/kami/notify/NoticeWorker.kt', import.meta.url), 'utf8')
  assert.match(worker, /it\.getString\("messageId"\) \+ "#" \+ it\.getLong\("messageSeq"\)/)
})

test('a chat counts as read only while its end is on the screen', () => {
  const end = new ChatEnd()
  end.sized(600); end.grew(400)
  assert.equal(end.inView, true, 'a short chat never scrolls')
  end.grew(2000)
  assert.equal(end.inView, false)
  end.jumped(99_999)
  assert.equal(end.below, 0); assert.equal(end.inView, true)
  end.scrolled(2000, 600, 1400 - nearEnd)
  assert.equal(end.inView, false)
  end.scrolled(2000, 600, 1401 - nearEnd)
  assert.equal(end.inView, true)
})

type Node = { key: string; type: string; content: string; children: Node[] }
const node = (type: string, content = '', ...children: Node[]): Node => ({ key: '', type, content, children })
const flat = (nodes: Node[]): string[] => nodes.flatMap(item => [...(item.content ? [item.type + ':' + item.content] : []), ...flat(item.children)])

test('named topics and apps stand out in a message, but not in links and code', () => {
  const mentions = mentionable([], [{ slug: 'work', title: 'Work' }, { slug: 'moms-house', title: "Mom's house" }] as never)
  const said = tagNodes([node('paragraph', '', node('strong', '', node('text', 'Tell @Work, and @Mom’s house!')), node('text', 'me@Work.com'),
    node('code_inline', '@Work'), node('link', '', node('text', '@Work')))], mentions)
  assert.deepEqual(flat(said), ['text:Tell ', 'mention:@Work', 'text:, and ', 'mention:@Mom’s house', 'text:!', 'text:me@Work.com', 'code_inline:@Work', 'text:@Work'])
  const keys = placeKeys(said)[0].children[0].children.map(item => item.key)
  assert.equal(new Set(keys).size, keys.length)
})

test('the Updated mark is written in every language', () => {
  for (const { id: code } of languages) {
    const { updated, show } = updatedText(code)
    assert.ok(updated && show)
    if (code !== 'en') assert.notDeepEqual({ updated, show }, updatedText('en'))
  }
})
