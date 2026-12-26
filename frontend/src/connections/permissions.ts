import type { Permission } from '../api/connectionCalls.ts'
import type { ConnectFlow } from './connectChat.ts'
import type { PermissionText } from './permissionText.ts'

/** The accounts whose owner can allow single parts, and what those are called. */
const accounts: Record<string, { name: string; parts: Record<string, string> }> = {
  google: { name: 'Google', parts: { mail: 'Gmail', calendar: 'Calendar', files: 'Drive' } },
  microsoft: { name: 'Microsoft', parts: { mail: 'Outlook mail', calendar: 'Outlook calendar', files: 'OneDrive' } },
}
export const permissionHints: Record<string, PermissionText> = { mail: 'Find and read your email', calendar: 'See your events', files: 'Find and read your files' }
export const accountName = (service: string) => accounts[service]?.name

type Card = { service: string; permissions?: string[] }

/** What the card asks for. The Host asks for mail when a card names nothing it knows. */
function wanted(card: Card) {
  const parts = Object.keys(accounts[card.service]?.parts ?? {}), named = parts.filter(id => card.permissions?.includes(id))
  return named.length ? named : parts.slice(0, 1)
}

/** What a Connect card shows. Everything comes from the Host, so that a card that is opened again,
 *  on any device and after any change in Settings or at the service, shows what is true now. */
export function connectView(card: Card, flow: ConnectFlow | undefined, touched: Record<string, boolean>) {
  const account = accounts[card.service]
  if (!account) return
  const asked = wanted(card), changes = flow?.changes === true
  const parts: Permission[] = flow?.permissions ?? Object.entries(account.parts).map(([id, name]) => ({ id, name, chosen: asked.includes(id), allowed: false, changes: false }))
  // To allow changes the card names what it needs. Reading can be extended freely.
  const rows = (changes ? parts.filter(part => asked.includes(part.id)) : parts).map(part => {
    const fixed = changes || part.allowed
    return { id: part.id, name: part.name, allowed: part.allowed && !changes, fixed, ticked: fixed || (touched[part.id] ?? part.chosen) }
  })
  const send = rows.filter(row => row.ticked && !row.allowed).map(row => row.id)
  const named = parts.filter(part => asked.includes(part.id)).map(part => part.name)
  const done = flow?.status === 'completed' || flow?.status === 'resuming'
  return {
    account: account.name, changes, rows, done,
    // Everything ticked can be allowed already. The tap then lets the work go on.
    send: send.length ? send : asked,
    title: named.length === 1 ? named[0] : account.name,
    ready: rows.some(row => row.ticked),
    connected: parts.filter(part => part.allowed && (asked.includes(part.id) || part.chosen)).map(part => part.name),
    refused: done ? parts.filter(part => part.chosen && !part.allowed || changes && asked.includes(part.id) && !part.changes).map(part => part.name) : [],
  }
}

/** The explanation behind "Find out more". */
export const explanation: readonly (readonly [PermissionText, PermissionText])[] = [
  ['Read', 'Kami reads only what you tick. It keeps a private copy on your server so that it can search it.'],
  ['Organize', 'The first time Kami needs to change something, {service} asks you to allow it. After that, Kami makes changes you can undo, such as archiving, without asking.'],
  ['Only with your approval', 'Sending, permanently deleting and anything else that cannot be undone. You see what will happen and tap a button. The AI cannot tap it for you.'],
  ['Your password', 'You enter it on the page of {service}. Kami never sees it.'],
  ['Where your data goes', 'Kami runs on your own server. What it reads for you is sent to the AI model you chose.'],
  ['Change your mind', 'Add or remove permissions under Settings → Accounts → Connections at any time. What you remove is also deleted from the copy on your server.'],
]

/** The choice after one tick in Settings, or nothing when it would be empty: that is what Remove is for. */
export function toggled(permissions: Permission[], id: string) {
  const next = permissions.filter(part => part.id === id ? !part.chosen : part.chosen).map(part => part.id)
  return next.length ? next : undefined
}
