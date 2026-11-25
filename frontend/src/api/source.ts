// Data source: recorded fixtures or the live API (design doc §32.12: the UI is built first on
// recorded fixtures). The active source is always shown in the UI, so fixture data can never be
// mistaken for real results (§27.2, AGENTS.md rule 5.10).
import { fixtureIncidents } from '../fixtures/incidents'
import { fixtureTimeline } from '../fixtures/timeline'
import { type ApiClient, type Incident, PROJECT_ID, type TimelinePage, createApiClient } from './client'

export type SourceKind = 'fixtures' | 'live'

export interface DataSource {
  kind: SourceKind
  listIncidents(): Promise<Incident[]>
  getTimeline(cursor?: string): Promise<TimelinePage>
}

export function fixtureSource(): DataSource {
  return {
    kind: 'fixtures',
    listIncidents: async () => fixtureIncidents,
    getTimeline: async () => fixtureTimeline,
  }
}

export class ApiRequestError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message)
    this.name = 'ApiRequestError'
  }
}

function fail(status: number, error: unknown): never {
  const e = (error ?? {}) as { code?: string; message?: string }
  throw new ApiRequestError(status, e.code ?? 'UNKNOWN', e.message ?? `request failed with HTTP ${status}`)
}

export function liveSource(client: ApiClient): DataSource {
  return {
    kind: 'live',
    async listIncidents() {
      const { data, error, response } = await client.GET('/projects/{projectId}/incidents', {
        params: { path: { projectId: PROJECT_ID } },
      })
      if (!data) fail(response.status, error)
      return data.items
    },
    async getTimeline(cursor) {
      const { data, error, response } = await client.GET('/projects/{projectId}/timeline', {
        params: { path: { projectId: PROJECT_ID }, query: cursor ? { cursor } : {} },
      })
      if (!data) fail(response.status, error)
      return data
    },
  }
}

export function sourceFromEnv(env: Record<string, string | undefined> = import.meta.env): DataSource {
  return env.VITE_DATA_SOURCE === 'live' ? liveSource(createApiClient(env.VITE_TM_TOKEN)) : fixtureSource()
}
