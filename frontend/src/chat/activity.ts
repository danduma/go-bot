import type { ToolBlock, Transcript } from './transcript.ts'

// What Kami does while a tool runs, and what it did, in words without tool names.
const activities: [RegExp, string, string][] = [
  [/calendar/, 'Working with your calendar…', 'Worked with your calendar'],
  [/mail|outlook/, 'Working with your mail…', 'Worked with your mail'],
  [/^web_search$/, 'Searching the web…', 'Searched the web'],
  [/^web_fetch$|browser/, 'Reading web pages…', 'Read web pages'],
  [/^(memory|session_search)$/, 'Looking through memories…', 'Looked through memories'],
  [/^(connected_|mcp__)/, 'Using a connected service…', 'Used a connected service'],
  [/^schedule_/, 'Working on scheduled tasks…', 'Worked on scheduled tasks'],
  [/^(glob|grep|read_?file)$/, 'Reading files…', 'Read files'],
  [/^((write|edit)_?file|present)$/, 'Working on files…', 'Worked on files'],
  [/^(bash|shell|shellexecute|job_output)$/, 'Running commands…', 'Ran commands'],
]
const other = ['Working on it…', 'Worked on it'] as const
/** Every line there is, so that a test can see that all are translated. */
export const activityTexts = [...activities.flatMap(([, now, done]) => [now, done]), ...other]

function activity(tool: string) {
  const found = activities.find(([names]) => names.test(tool))
  return found ? { now: found[1], done: found[2] } : { now: other[0], done: other[1] }
}

/** One plain line for the tools of one stretch of an answer. */
export function activityLine(tools: ToolBlock[], results: Transcript['toolResults'], t: (key: string) => string) {
  const running = tools.filter(tool => !results[tool.callId]?.status).at(-1)
  const issues = tools.filter(tool => ['failed', 'cancelled'].includes(results[tool.callId]?.status ?? '')).length
  const text = running ? t(activity(running.name).now) : [...new Set(tools.map(tool => t(activity(tool.name).done)))].join(' · ')
  return { text, running: running !== undefined, issues }
}
