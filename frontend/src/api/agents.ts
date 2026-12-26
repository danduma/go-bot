import { request } from './controller.ts'
import { agentCalls } from './agentCalls.ts'

export type * from './agentCalls.ts'

export const agentsAPI = (user: string) => agentCalls((path, options) => request(path, options, user))
