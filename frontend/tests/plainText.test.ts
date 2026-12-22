import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { spokenText } from '../src/chat/plainText.ts'

test('a voice reads the prose and leaves out code, links and one-tap replies', () => {
  const spoken = spokenText('# Done\n\nRun **this**:\n\n```sh\nrm old.txt\n```\n\n- See [the guide](https://example.com/a)\n\n```replies\nThanks\nShow me\n```')
  assert.doesNotMatch(spoken, /rm old|example\.com|Thanks|[#*`•]/)
  assert.match(spoken, /Done/); assert.match(spoken, /Run this:/); assert.match(spoken, /See the guide/)
})

test('an unfinished code block is not read', () => {
  assert.equal(spokenText('Here it is:\n```js\nconst a = 1'), 'Here it is:')
})
