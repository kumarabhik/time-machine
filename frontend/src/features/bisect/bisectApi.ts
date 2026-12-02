import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type Bisect = components['schemas']['Bisect']
export type BisectStep = components['schemas']['BisectStep']
export type StartBisectRequest = components['schemas']['StartBisectRequest']

/** The bisect endpoints; injectable so tests never reach a server. Errors carry the API's code. */
export type BisectApi = {
  /** The investigation's newest bisect, or null when it has none. */
  get: (investigationId: string) => Promise<Bisect | null>
  start: (investigationId: string, body: StartBisectRequest) => Promise<Bisect>
}

function failure(status: number, error: unknown): Error {
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

export const bisectApiLive: BisectApi = {
  async get(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/bisect', {
      params: { path: { investigationId } },
    })
    if (data) return data
    if (response.status === 404) return null
    throw failure(response.status, error)
  },
  async start(investigationId, body) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/bisect', {
      params: { path: { investigationId } },
      body,
    })
    if (data) return data
    throw failure(response.status, error)
  },
}

export const shaPattern = /^[0-9a-f]{40}$/
