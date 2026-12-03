import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type JuryRecord = components['schemas']['JuryRecord']
export type JuryAction = components['schemas']['JuryAction']
export type JuryActionRequest = components['schemas']['JuryActionRequest']

/** The jury endpoints; injectable so tests never reach a server. Errors carry the API's code. */
export type JuryApi = {
  get: (investigationId: string) => Promise<JuryRecord>
  record: (investigationId: string, body: JuryActionRequest) => Promise<JuryAction>
}

function failure(status: number, error: unknown): Error {
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

export const juryApiLive: JuryApi = {
  async get(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/jury', {
      params: { path: { investigationId } },
    })
    if (data) return data
    throw failure(response.status, error)
  },
  async record(investigationId, body) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/jury', {
      params: { path: { investigationId } },
      body,
    })
    if (data) return data
    throw failure(response.status, error)
  },
}

/** Whether a decision disagrees with the Judge (the server decides the same way and records it). */
export function overridesJudge(action: JuryActionRequest['action'], verdict: string): boolean {
  if (action === 'ACCEPT') return verdict !== 'PROVEN'
  if (action === 'REJECT') return verdict === 'PROVEN'
  return false
}
