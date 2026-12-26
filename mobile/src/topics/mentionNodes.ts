import { mentionParts, type Mention } from '../../../frontend/src/chat/mentions.ts'

type Node = { type: string; content: string; children: Node[] }
// The parser turns straight quotes into curly ones, and names keep what the owner typed.
const straight = (text: string) => text.replace(/[‘’]/g, "'").replace(/[“”]/g, '"')

/** Gives each topic and app that the owner named a node of its own. Code and links stay as they are. */
export function tagNodes<T extends Node>(nodes: T[], mentions: Mention[]): T[] {
  const all = mentions.map(item => ({ ...item, name: straight(item.name) }))
  const split = (list: T[]): T[] => list.flatMap(node => {
    if (node.type === 'link' || node.type === 'blocklink') return [node]
    if (node.type !== 'text' || !node.content.includes('@')) return [{ ...node, children: split(node.children as T[]) }]
    let at = 0
    return mentionParts(straight(node.content), all).map(part => {
      const length = typeof part === 'string' ? part.length : part.text.length, content = node.content.slice(at, at += length)
      return { ...node, content, ...(typeof part !== 'string' && { type: 'mention' }) }
    })
  })
  return split(nodes)
}
