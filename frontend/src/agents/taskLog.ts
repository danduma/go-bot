export type LogEntry = { by: 'kami' | 'agent' | 'tool'; text: string }

// The Host's record of a task holds each message as its agent got it, so with what the engine puts around it.
const instructions = 'Updated instructions from Kami:\n', envelope = 'New external conversation messages:\n'
const author = /^\n\[[^\n]*\] Author: \{[^\n]*\}\n(?:Mentions: \[[^\n]*\]\n)?/
const handover = '\nContinue the same task in this folder. Earlier file changes are already in the folder;'

/** What Kami told the agent, without the instructions and names that the engine adds for it. */
function told(message: string) {
  let text = message
  if (text.startsWith(instructions)) {
    const start = text.indexOf(envelope)
    if (start < 0) return '' // The Host cut the message before its own words began.
    text = text.slice(start)
  }
  if (text.startsWith(envelope)) {
    const [head = ''] = author.exec(text = text.slice(envelope.length)) ?? []
    text = text.slice(head.length).trim()
    return head.startsWith('\n[question:') ? answered(text) : text
  }
  // A new conversation is told everything again, which the log has already.
  const again = text.indexOf(handover)
  return (again < 0 ? text : text.slice(0, again)).trim()
}
/** The answer to a question is sent as JSON. */
function answered(text: string) {
  try {
    const { answers, decision } = JSON.parse(text) as { answers?: Record<string, string[]>; decision?: string }
    return Object.values(answers ?? {}).flat().join('\n') || decision || text
  } catch { return text }
}

function entry(message: string): LogEntry | undefined {
  const [, kind, rest] = /^(User|Assistant|Tool|Question to Kami, id [^:\n]*): ([^]*)$/.exec(message) ?? []
  // What another agent wrote is among the messages between agents.
  if (!kind) return /^Agent [^\n]*: (?:New external conversation messages|Updated instructions from Kami):\n/.test(message) ? undefined : { by: 'agent', text: message.trim() }
  return kind === 'User' ? { by: 'kami', text: told(rest) } : { by: kind === 'Tool' ? 'tool' : 'agent', text: rest.trim() }
}

/** The log of a task. The last words of the agent are its result, which the card shows on its own. */
export function taskLog(messages: readonly string[], result = ''): LogEntry[] {
  const log = messages.flatMap(message => entry(message) ?? []).filter(item => item.text)
  const last = log.map(item => item.by).lastIndexOf('agent')
  // The Host cuts a long message, and can add a note to the result.
  const said = log[last]?.text.replace(/…$/, '')
  if (said && result.trim().startsWith(said)) log.splice(last, 1)
  return log
}
