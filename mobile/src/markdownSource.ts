type Token = { map: [number, number] | null; type: string; meta?: Record<string, unknown> | null }
type Parser = { core: { ruler: { after(rule: string, name: string, run: (state: { src: string; tokens: Token[] }) => void): void } } }

/** Keeps the original source on tables and code before the library creates its nodes, for the copy buttons. */
export function keepSource<T extends Parser>(parser: T) {
  parser.core.ruler.after('block', 'copy-markdown-source', state => {
    const lines = state.src.split('\n')
    for (const token of state.tokens) {
      if (token.map && ['table_open', 'fence', 'code_block'].includes(token.type)) {
        token.meta = { ...token.meta, markdownSource: lines.slice(token.map[0], token.map[1]).join('\n').replace(/\n$/, '') }
      }
    }
  })
  return parser
}

type Node = { key: string; type: string; children: Node[] }

/** Names each node by its place. The library picks new keys on every parse, which
 *  would build a streamed reply again, and lose a table's scroll position, each time. */
export function placeKeys<T extends Node>(nodes: T[], parent = ''): T[] {
  nodes.forEach((node, index) => {
    node.key = parent + index + '_' + node.type
    placeKeys(node.children, node.key + '/')
  })
  return nodes
}
