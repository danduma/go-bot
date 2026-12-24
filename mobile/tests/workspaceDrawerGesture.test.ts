import test from 'node:test'
import assert from 'node:assert/strict'
import { beginDrawerGesture, captureDrawerGesture } from '../src/workspaceDrawerGesture.ts'

const right = { dx: 90, dy: 2, numberActiveTouches: 1 }
const left = { ...right, dx: -90 }

test('only a right swipe starting within the left 24 points opens a closed drawer', () => {
  for (const x of [0, 8, 24]) assert.equal(captureDrawerGesture(beginDrawerGesture(x, 0, true, 1), right), true)
  for (const x of [-1, 25, 140, 389]) assert.equal(captureDrawerGesture(beginDrawerGesture(x, 0, true, 1), right), false)
})

test('an App leaves edge swipes to its page while an already-open drawer can still be closed', () => {
  for (const x of [0, 12, 24, 180]) assert.equal(captureDrawerGesture(beginDrawerGesture(x, 0, true, 1, false), right), false)
  assert.equal(captureDrawerGesture(beginDrawerGesture(360, 312, true, 1, false), left), true)
  assert.equal(captureDrawerGesture(beginDrawerGesture(180, 312, true, 1, false), left), false)
})

test('content swipes keep their owner even after reaching the image boundary or changing direction', () => {
  const images = beginDrawerGesture(180, 0, true, 1)
  assert.equal(captureDrawerGesture(images, left), false)
  assert.equal(captureDrawerGesture(images, { ...right, dx: 240 }), false)
  const firstImage = beginDrawerGesture(110, 0, true, 1)
  assert.equal(captureDrawerGesture(firstImage, right), false)
})

test('an open drawer closes only from the exposed page, leaving the sidebar to scroll', () => {
  for (const x of [312, 340, 389]) assert.equal(captureDrawerGesture(beginDrawerGesture(x, 312, true, 1), left), true)
  for (const x of [0, 24, 180, 311]) assert.equal(captureDrawerGesture(beginDrawerGesture(x, 312, true, 1), left), false)
  assert.equal(captureDrawerGesture(beginDrawerGesture(180, 156, true, 1), left), true)
})

test('vertical scrolling cannot later turn into a drawer drag', () => {
  for (const [x, offset] of [[12, 0], [360, 312]]) {
    const intent = beginDrawerGesture(x, offset, true, 1)
    assert.equal(captureDrawerGesture(intent, { ...right, dx: 2, dy: 28 }), false)
    assert.equal(captureDrawerGesture(intent, offset ? left : right), false)
  }
})

test('small movements and diagonal drags do not capture taps or scrolling', () => {
  const intent = beginDrawerGesture(12, 0, true, 1)
  assert.equal(captureDrawerGesture(intent, { ...right, dx: 8 }), false)
  assert.equal(captureDrawerGesture(intent, { ...right, dx: 16, dy: 12 }), false)
  assert.equal(captureDrawerGesture(intent, right), true)
})

test('pinch gestures and disabled navigation never get captured', () => {
  assert.equal(captureDrawerGesture(beginDrawerGesture(12, 0, false, 1), right), false)
  assert.equal(captureDrawerGesture(beginDrawerGesture(12, 0, true, 2), right), false)
  const intent = beginDrawerGesture(12, 0, true, 1)
  assert.equal(captureDrawerGesture(intent, { ...right, numberActiveTouches: 2 }), false)
  assert.equal(captureDrawerGesture(intent, right), false)
})

test('a swipe in the wrong direction cannot reverse into a drawer gesture', () => {
  const opening = beginDrawerGesture(12, 0, true, 1)
  assert.equal(captureDrawerGesture(opening, left), false)
  assert.equal(captureDrawerGesture(opening, right), false)
  const closing = beginDrawerGesture(360, 312, true, 1)
  assert.equal(captureDrawerGesture(closing, right), false)
  assert.equal(captureDrawerGesture(closing, left), false)
})
