import assert from 'node:assert/strict'
import test from 'node:test'
import { BoardState, type BoardCalls } from '../src/board/boardState.ts'
import type { Board } from '../src/board/board.ts'

const board = (feedBrief: string): Board => ({ goals: [], ideas: [], feed: [], media: [], feedBrief, personality: '', checkIns: 'normal', running: false })
function setup() {
  const loads: ((board: Board) => void)[] = []
  const state = new BoardState({ load: () => new Promise<Board>(resolve => loads.push(resolve)) } as Partial<BoardCalls> as BoardCalls, { enabled: async () => true, turnOn: async () => {} })
  return { state, loads }
}
const edited = (old: Board) => ({ ...old, feedBrief: 'edited' })

test('a read that began before an edit cannot undo it', async () => {
  const { state, loads } = setup()
  const first = state.load(); loads[0](board('saved')); await first
  const old = state.load()
  assert.equal(await state.change(edited, async () => {}), true)
  loads[1](board('saved')); await old
  assert.equal(state.snapshot().board?.feedBrief, 'edited')
})

test('a failed save restores the page and keeps its message after the reload', async () => {
  const { state, loads } = setup()
  const first = state.load(); loads[0](board('saved')); await first
  const change = state.change(edited, async () => { throw new Error('offline') })
  await new Promise(resolve => setImmediate(resolve))
  loads[1](board('saved'))
  assert.equal(await change, false)
  assert.equal(state.snapshot().board?.feedBrief, 'saved')
  assert.equal(state.snapshot().saveError, 'Could not save. Try again.')
  const later = state.load(); loads[2](board('saved')); await later
  assert.equal(state.snapshot().saveError, 'Could not save. Try again.')
})

test('polls wait for the read before them and for running saves', async () => {
  const { state, loads } = setup()
  state.poll(); state.poll()
  assert.equal(loads.length, 1)
})
