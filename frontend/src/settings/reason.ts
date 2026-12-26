import { refusal } from '../api/connections'
import { APIError } from '../api/controller'

/** The reason a change was refused, as the Host or the service explains it. */
export function reason(error: unknown, fallback: string) {
  const message = error instanceof APIError ? (error.details as { message?: string } | null)?.message : undefined
  return refusal(message, fallback)
}
