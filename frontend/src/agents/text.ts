import { signInEnded, taskActive } from './AgentsManager.ts'
import type { AgentAccount, AgentTask, AgentWorker } from '../api/agentCalls.ts'
import type { BotState } from '../bots/bits.ts'

type T = (text: string, values?: Record<string, string | number>) => string

export const cliNames: Record<string, string> = { codex: 'Codex', claude: 'Claude Code', agy: 'Antigravity', opencode: 'OpenCode' }
export const cliMakers: Record<string, string> = {
  codex: 'With a ChatGPT subscription', claude: 'With a Claude subscription', agy: 'With a Google account', opencode: 'With an API key, or an account of many providers',
}

/** The time today, and otherwise with its day. */
export function resetTime(at: string, language: string, now = new Date()) {
  const date = new Date(at)
  if (!Number.isFinite(date.getTime())) return ''
  const time = { hour: 'numeric', minute: '2-digit' } as const
  if (date.toDateString() === now.toDateString()) return date.toLocaleTimeString(language, time)
  const soon = Math.abs(date.getTime() - now.getTime()) < 6 * 86_400_000
  return date.toLocaleString(language, soon ? { weekday: 'short', ...time } : { month: 'short', day: 'numeric', ...time })
}

/** The CLIs name their limits 5h, weekly or weekly opus. */
export function windowName(name: string, t: T) {
  const hours = /^(\d+)h$/.exec(name)
  if (hours) return t('{count} hours', { count: hours[1] })
  const [first, ...rest] = name.split(' ')
  return [first.toLowerCase() === 'weekly' ? t('Weekly') : first, ...rest].join(' ')
}

const used = (reset: string, t: T) => reset ? t('Used up until {time}', { time: reset }) : t('Used up')

export function accountState({ account, signedIn, signIn, quota }: AgentAccount, t: T, language: string, now = new Date()) {
  if (signIn && !signInEnded(signIn)) return t('Signing in…')
  if (!account.enabled) return t('Turned off')
  if (!signedIn) return t('Sign-in needed')
  if (!quota.blocked) return t('Ready')
  const resets = (quota.windows ?? []).filter(window => window.usedPercent >= 100 && window.resetsAt).map(window => window.resetsAt!).sort()
  return used(resets.length ? resetTime(resets.at(-1)!, language, now) : '', t)
}

export function taskState(task: AgentTask, t: T) {
  if (task.state === 'waiting') {
    if (task.questions?.length) return t('Waiting for an answer')
    if (task.helpers?.some(taskActive)) return t('Waiting for helpers')
    return t(task.background ? 'Waiting for a command' : 'Waiting')
  }
  return t({ queued: 'Queued', running: 'Working', completed: 'Done', failed: 'Failed', cancelled: 'Stopped' }[task.state])
}
export const taskPose: Record<AgentTask['state'], BotState> = { queued: 'thinking', running: 'working', waiting: 'waiting', completed: 'done', failed: 'blocked', cancelled: 'idle' }

/** Why it failed, in the words of the client where it knows the reason. */
export function taskFailure({ failure }: AgentTask, t: T, language: string) {
  if (!failure) return ''
  if (failure.code === 'quota_exceeded') return used(failure.resetsAt ? resetTime(failure.resetsAt, language) : '', t)
  return failure.code === 'authentication_required' ? t('Sign-in needed') : failure.message
}
export const workerText = (worker: AgentWorker) => [...new Set([cliNames[worker.cli] ?? worker.cli, worker.name]), [worker.model, worker.effort].filter(Boolean).join(' ')].filter(Boolean).join(' · ')

export function elapsed(milliseconds: number) {
  const seconds = Math.max(0, Math.floor(milliseconds / 1000)), two = (value: number) => String(value).padStart(2, '0')
  const minutes = Math.floor(seconds / 60), hours = Math.floor(minutes / 60)
  return (hours ? hours + ':' + two(minutes % 60) : String(minutes)) + ':' + two(seconds % 60)
}
