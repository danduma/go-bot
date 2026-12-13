import type { Block } from '../chat/transcript.ts'
import type { Message } from './types.ts'

export type Presentation = {
  sessionId: string
  event: { seq: number; time: number; data: { turn: number; delivery: true; message: { id: string; blocks: Block[] } } }
}
export type TimelineMessage = Message & { presentation?: Presentation }

// Display only: native deliveries never enter Team storage, sequence cursors,
// group deltas or mention routing.
export function groupTimeline(messages: Message[], presentations: Presentation[], sender: Message['sender'] = { kind: 'coordinator', id: 'coordinator', name: 'Coordinator' }): TimelineMessage[] {
  const rows: TimelineMessage[] = [...messages, ...presentations.map(presentation => ({
    id: `present:${presentation.sessionId}:${presentation.event.seq}`,
    seq: '0',
    at: new Date(presentation.event.time).toISOString(),
    sender,
    content: [], targets: [], presentation,
  }))]
  return rows.sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
}
