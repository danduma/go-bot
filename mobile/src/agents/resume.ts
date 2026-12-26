import { signInEnded, type AgentsManager } from '../../../frontend/src/agents/AgentsManager.ts'

/** Remembers for which sign-in the person left for the browser. The system may end the app meanwhile. */
export class SignInNote {
  private id?: string
  private file: { read(): string; write(text: string): void }
  constructor(file: { read(): string; write(text: string): void }) { this.file = file }
  read() {
    if (this.id === undefined) try { this.id = this.file.read().trim() } catch { this.id = '' }
    return this.id
  }
  keep(id: string) {
    this.id = id
    try { this.file.write(id) } catch { /* It still works while the app stays open. */ }
  }
  forget(id: string) { if (this.read() === id) this.keep('') }
}

/** Opens the sign-in that this phone was in the middle of. The attempt itself lives on the Host. */
export function resumeSignIn(manager: AgentsManager, note: SignInNote, open: (attempt: string) => void) {
  const id = note.read()
  if (!id) return () => {}
  let stop = () => {}
  const look = () => {
    if (!manager.overview.loaded) return
    stop()
    const attempt = manager.signIn(id)
    if (attempt && !signInEnded(attempt)) open(id)
    else note.forget(id)
  }
  stop = manager.subscribe('accounts', look)
  look()
  return () => stop()
}
