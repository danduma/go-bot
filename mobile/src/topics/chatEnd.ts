// This close to the end the last message is on the screen.
export const nearEnd = 92

/** Where the chat is scrolled to, and whether its end is in view. Android can drop the scroll event of
 *  a jump, and a chat that fits the screen never sends one, so a jump is noted here as well. */
export class ChatEnd {
  private content = 0
  private view = 0
  private offset = 0
  scrolled(content: number, view: number, offset: number) { this.content = content; this.view = view; this.offset = offset }
  grew(content: number) { this.content = content }
  sized(view: number) { this.view = view }
  jumped(offset: number) { this.offset = Math.max(0, Math.min(offset, this.content - this.view)) }
  get below() { return this.content - this.view - this.offset }
  get inView() { return this.below < nearEnd }
}
