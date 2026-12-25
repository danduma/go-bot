import type { Part } from './timing.ts'

/** How much of a part of the chat in `panel` shows, with every fade around it, or nothing if it is not on the page. */
export function partOpacity(panel: Element | null, part: Part): number | undefined {
  const selector = part === 'sign' ? '.generation-row'
    : 'id' in part ? `.message[data-message="${CSS.escape(part.id)}"]` : `.assistant-message[data-turn="${part.turn}"]`
  // Text arrives at the end, also when another message splits an answer.
  let element = Array.from(panel?.querySelectorAll(selector) ?? []).at(-1) ?? null
  if (!element) return
  let opacity = 1
  for (; element; element = element.parentElement) opacity *= Number(getComputedStyle(element).opacity)
  return opacity
}
