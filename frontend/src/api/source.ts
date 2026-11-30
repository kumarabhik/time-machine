// Data source: recorded fixtures or the live API (design doc §32.12: the UI is built first on
// recorded fixtures). The active source is always shown in the UI, so fixture data can never be
// mistaken for real results (§27.2, AGENTS.md rule 5.10).
import { fixtureIncidents } from '../fixtures/incidents'
import { fixtureFeasibility, fixtureInvestigation } from '../fixtures/investigation'
import { fixtureTimeline } from '../fixtures/timeline'
import { fixtureCourtroomEvents } from '../fixtures/courtroomEvents'
import {
  type EventStreamListener,
  type InvestigationEvent,
  watchLiveInvestigationEvents,
} from './investigationEvents'
import {
  type ApiClient,
  type FeasibilityReport,
  type Incident,
  type Investigation,
  PROJECT_ID,
  type TimelinePage,
  createApiClient,
} from './client'
import { fixtureCounterfactual, fixtureReport } from '../fixtures/courtroom'
import type { components } from './schema'

export type ResultsBundle = components['schemas']['ResultsBundle']
export type Report = components['schemas']['Report']
export type Trial = components['schemas']['Trial']
export type { EventStreamListener, InvestigationEvent }

export type SourceKind = 'fixtures' | 'live'

export interface DemoStatus {
  mode: 'replay' | 'live'
  guest: boolean
  rate_limit_per_minute: number
  kill_switch: boolean
}

export interface DemoResetResult {
  status: number
  retryAfter?: string
}

export interface DataSource {
  kind: SourceKind
  listIncidents(): Promise<Incident[]>
  getTimeline(cursor?: string): Promise<TimelinePage>
  /** Starts an investigation, or returns the one already active for the incident. */
  startInvestigation(incidentId: string): Promise<string>
  getInvestigation(id: string): Promise<Investigation>
  getFeasibility(id: string): Promise<FeasibilityReport>
  getResults(id: string): Promise<ResultsBundle>
  getReport(id: string): Promise<Report>
  getTrial(id: string): Promise<Trial>
  getDemoStatus(): Promise<DemoStatus>
  resetDemoSession(): Promise<DemoResetResult>
  watchInvestigationEvents(id: string, listener: EventStreamListener): () => void
  /** Explicitly accepts an APPROXIMATE replay (POST /context with proceed_approximate). */
  proceedApproximate(id: string): Promise<Investigation>
}

export function fixtureSource(): DataSource {
  let investigation = fixtureInvestigation
  return {
    kind: 'fixtures',
    listIncidents: async () => fixtureIncidents,
    getTimeline: async () => fixtureTimeline,
    startInvestigation: async () => investigation.id,
    getInvestigation: async () => investigation,
    getFeasibility: async () => fixtureFeasibility,
    getResults: async () => fixtureCounterfactual,
    getReport: async () => structuredClone(fixtureReport),
    getTrial: async (id) => ({ investigation_id: id, attempts: [], prosecutor_cases: [] }),
    getDemoStatus: async () => ({ mode: 'replay', guest: true, rate_limit_per_minute: 60, kill_switch: false }),
    resetDemoSession: async () => ({ status: 501 }),
    watchInvestigationEvents: (_id, listener) => {
      let active = true
      const timer = setTimeout(() => {
        if (!active) return
        for (const event of fixtureCourtroomEvents) listener.onEvent(event)
        listener.onState('connected')
      }, 0)
      return () => {
        active = false
        clearTimeout(timer)
      }
    },
    proceedApproximate: async () => {
      investigation = { ...investigation, state: 'BUILDING_MANIFEST', version: investigation.version + 1 }
      return investigation
    },
  }
}

export class ApiRequestError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly existingInvestigationId?: string,
    readonly retryAfter?: string,
  ) {
    super(message)
    this.name = 'ApiRequestError'
  }
}

function fail(status: number, error: unknown, retryAfter?: string): never {
  const e = (error ?? {}) as { code?: string; message?: string; existing_investigation_id?: string }
  throw new ApiRequestError(
    status,
    e.code ?? 'UNKNOWN',
    e.message ?? `request failed with HTTP ${status}`,
    e.existing_investigation_id,
    retryAfter,
  )
}

export function liveSource(
  client: ApiClient,
  options: { token?: string; fetchImpl?: typeof fetch; eventBaseUrl?: string } = {},
): DataSource {
  const fetchImpl = options.fetchImpl ?? fetch
  const authHeaders: HeadersInit = options.token ? { Authorization: `Bearer ${options.token}` } : {}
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
    async startInvestigation(incidentId) {
      const { data, error, response } = await client.POST('/incidents/{incidentId}/investigations', {
        params: { path: { incidentId }, header: { 'Idempotency-Key': `ui-${incidentId}-${crypto.randomUUID()}` } },
        body: { mode: 'reproduce_and_repair', max_patch_attempts: 3, allow_approximate_replay: false },
      })
      if (data) return data.investigation_id
      const e = (error ?? {}) as { code?: string; existing_investigation_id?: string }
      // One active investigation per incident (T04): resume it instead of failing.
      if (response.status === 409 && e.code === 'ACTIVE_INVESTIGATION_EXISTS' && e.existing_investigation_id) {
        return e.existing_investigation_id
      }
      fail(response.status, error, response.headers.get('Retry-After') ?? undefined)
    },
    async getInvestigation(id) {
      const { data, error, response } = await client.GET('/investigations/{investigationId}', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getFeasibility(id) {
      const { data, error, response } = await client.GET('/investigations/{investigationId}/feasibility', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getResults(id) {
      const { data, error, response } = await client.GET('/investigations/{investigationId}/results', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getReport(id) {
      const { data, error, response } = await client.GET('/investigations/{investigationId}/report', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getTrial(id) {
      const { data, error, response } = await client.GET('/investigations/{investigationId}/trial', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getDemoStatus() {
      const response = await fetchImpl('/api/v1/demo/status', { headers: authHeaders })
      if (!response.ok) fail(response.status, await response.json().catch(() => undefined), response.headers.get('Retry-After') ?? undefined)
      const value: unknown = await response.json()
      if (!isDemoStatus(value)) throw new ApiRequestError(502, 'INVALID_DEMO_STATUS', 'The demo status response is incomplete.')
      return value
    },
    async resetDemoSession() {
      const response = await fetchImpl('/api/v1/demo/session/reset', { method: 'POST', headers: authHeaders })
      return { status: response.status, ...(response.headers.get('Retry-After') ? { retryAfter: response.headers.get('Retry-After') as string } : {}) }
    },
    watchInvestigationEvents(id, listener) {
      return watchLiveInvestigationEvents(id, listener, {
        token: options.token,
        fetchImpl: options.fetchImpl,
        baseUrl: options.eventBaseUrl,
      })
    },
    async proceedApproximate(id) {
      const { data, error, response } = await client.POST('/investigations/{investigationId}/context', {
        params: { path: { investigationId: id } },
        body: { proceed_approximate: true },
      })
      if (!data) fail(response.status, error)
      return data
    },
  }
}

function isDemoStatus(value: unknown): value is DemoStatus {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const status = value as Record<string, unknown>
  return (status.mode === 'replay' || status.mode === 'live')
    && typeof status.guest === 'boolean'
    && typeof status.rate_limit_per_minute === 'number'
    && Number.isFinite(status.rate_limit_per_minute)
    && typeof status.kill_switch === 'boolean'
}

export function sourceFromEnv(env: Record<string, string | undefined> = import.meta.env): DataSource {
  return env.VITE_DATA_SOURCE === 'live'
    ? liveSource(createApiClient(env.VITE_TM_TOKEN), { token: env.VITE_TM_TOKEN })
    : fixtureSource()
}
