import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type AutoInvestigationStatus = components['schemas']['AutoInvestigationStatus']

/** The automatic investigation status endpoint (read-only); injectable for tests. */
export interface AutoInvestigationApi {
  get(projectId: string): Promise<AutoInvestigationStatus>
}

export const liveAutoInvestigationApi: AutoInvestigationApi = {
  async get(projectId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/projects/{projectId}/auto-investigation', { params: { path: { projectId } } })
    if (data) return data
    const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
    throw new Error(`HTTP ${response.status} (${detail})`)
  },
}
