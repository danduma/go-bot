/** A message waiting for the owner to send it, as the Host saved it: an approval request with
 *  its ID and the hash of this version. It comes only in the chat's own state from the Host
 *  (`drafts.state` and the transcript page), never from a tool result, so no model can make one. */
export type SavedDraft = DraftText & { id: string; hash: string; account?: string; attachments?: string[] }
export type DraftText = { to: string; cc?: string; bcc?: string; subject?: string; body: string }
export const draftFields = ['to', 'cc', 'bcc', 'subject', 'body'] as const

export function draftText(draft: DraftText): DraftText {
  return Object.fromEntries(draftFields.filter(field => draft[field] !== undefined).map(field => [field, draft[field]])) as DraftText
}

/** The owner's answer. Send is the approval, so it has the text on the screen and the version it was made from. */
export function draftAnswer(draft: SavedDraft, text?: DraftText) {
  return { path: '/v1/approvals/' + encodeURIComponent(draft.id), body: text ? { allow: true, hash: draft.hash, draft: draftText(text) } : { allow: false, hash: draft.hash } }
}

// Edits outlive the card, because a chat can be left before sending.
const edits = new Map<string, DraftText>()
const editKey = (draft: SavedDraft) => draft.id + '/' + draft.hash
export const editedDraft = (draft: SavedDraft) => edits.get(editKey(draft)) ?? draftText(draft)
export function keepDraft(draft: SavedDraft, text: DraftText | undefined) {
  if (text) edits.set(editKey(draft), text)
  else edits.delete(editKey(draft))
}
