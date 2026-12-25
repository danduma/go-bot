const { test } = require('node:test')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const path = require('node:path')

// The session is shared with spoken replies: .record would keep them silent after dictation.
test('iPhone dictation leaves the audio session able to speak a reply aloud', () => {
  const source = readFileSync(path.join(__dirname, '../modules/voice-capture/ios/VoiceCaptureModule.swift'), 'utf8')
  const [, category, options] = source.match(/setCategory\((\.\w+), mode: \.\w+(?:, options: \[([^\]]*)\])?\)/)
  assert.equal(category, '.playAndRecord')
  assert.match(options ?? '', /\.defaultToSpeaker/)
})
