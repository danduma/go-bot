import type { ModelEndpoint, ModelSelection, ModelSettings } from '../api/controller'

export type ReasoningEffort = 'low' | 'medium' | 'high' | 'xhigh'
export const efforts: ReasoningEffort[] = ['low', 'medium', 'high', 'xhigh']
export const effortNames: Record<ReasoningEffort, string> = { low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high' }

// Anthropic Messages endpoints have no effort parameter.
export const supportsEffort = (endpoint?: ModelEndpoint) => !!endpoint && (endpoint.protocol ?? 'responses') === 'responses'

// The chat's own choice wins, then the endpoint default, then the deployment default.
export function activeEffort(settings?: ModelSettings, selection?: Partial<ModelSelection> | null): ReasoningEffort | undefined {
  const endpoint = settings?.endpoints[selection?.endpointId ?? '']
  if (!supportsEffort(endpoint)) return undefined
  return selection?.reasoningEffort || endpoint?.reasoningEffort || settings?.defaultReasoningEffort
}
