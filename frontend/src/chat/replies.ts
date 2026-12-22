// A message can end with a fenced "replies" block: one-tap answers for the
// user. The block is hidden as soon as it starts arriving.
export function splitReplies(text: string): { text: string; replies: string[] } {
  text = text.replace(/\n\s*```r(?:e(?:p(?:l(?:ie?)?)?)?)?$/, '')
  const lines = text.split('\n')
  const start = lines.map(line => /^\s*```replies\s*$/.test(line)).lastIndexOf(true)
  if (start < 0) return { text, replies: [] }
  const rest = lines.slice(start + 1)
  const end = rest.findIndex(line => /^\s*```\s*$/.test(line))
  if (end >= 0 && rest.slice(end + 1).some(line => line.trim())) return { text, replies: [] }
  const replies = end < 0 ? [] : rest.slice(0, end).map(line => line.replace(/^\s*(?:[-*•]|\d+[.)])\s+/, '').trim()).filter(Boolean).slice(0, 4)
  return { text: lines.slice(0, start).join('\n').trimEnd(), replies }
}
