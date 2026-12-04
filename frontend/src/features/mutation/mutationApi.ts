import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type MutationRun = components['schemas']['MutationRun']
export type MutationMutant = components['schemas']['MutationMutant']

/** The mutation-run endpoints; injectable so tests never reach a server. Errors carry the API's code. */
export type MutationApi = {
  list: (investigationId: string) => Promise<MutationRun[]>
  start: (investigationId: string) => Promise<MutationRun>
}

function failure(status: number, error: unknown): Error {
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

export const mutationApiLive: MutationApi = {
  async list(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/mutation-runs', {
      params: { path: { investigationId } },
    })
    if (data) return data.items
    throw failure(response.status, error)
  },
  async start(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/mutation-runs', {
      params: { path: { investigationId } },
      body: {},
    })
    if (data) return data
    throw failure(response.status, error)
  },
}
