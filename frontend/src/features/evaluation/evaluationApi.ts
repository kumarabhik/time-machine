import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type EvaluationSummary = components['schemas']['EvaluationSummary']

/** The evaluation endpoint; injectable so tests never reach a server. Errors carry the API's code. */
export interface EvaluationApi {
  get(projectId: string): Promise<EvaluationSummary>
}

export const liveEvaluationApi: EvaluationApi = {
  async get(projectId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/projects/{projectId}/evaluation', { params: { path: { projectId } } })
    if (data) return data
    const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
    throw new Error(`HTTP ${response.status} (${detail})`)
  },
}

const names: Record<string, string> = {
  reproduction_rate: 'Reproduction rate',
  repair_success_rate: 'Repair success rate',
  investigation_duration: 'Investigation duration',
  provider_requests_per_investigation: 'Provider requests per investigation',
  false_validation_rate: 'False validation rate',
  root_cause_accuracy: 'Root cause accuracy',
  sandbox_startup: 'Sandbox startup',
  cost_usd: 'Cost in dollars',
  cleanup_reliability: 'Cleanup reliability',
  capture_overhead: 'Capture overhead',
}

/** A readable metric name; an unknown metric keeps its key. */
export const metricName = (metric: string): string => names[metric] ?? metric
