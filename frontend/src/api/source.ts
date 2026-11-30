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

export type DemoStatus = components['schemas']['DemoStatus']

export interface DemoResetResult {
  status: number
  code?: string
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
  cancelInvestigation(id: string): Promise<Investigation>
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
    cancelInvestigation: async (id) => ({ ...investigation, id, state: 'UNRESOLVED' }),
    getDemoStatus: async () => ({ mode: 'replay', guest: true, kill_switch: false, runs_per_hour: 3, runs_left_this_hour: 3, active_runs: 0, max_active_runs: 2 }),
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
    async cancelInvestigation(id) {
      const { data, error, response } = await client.POST('/investigations/{investigationId}/cancel', {
        params: { path: { investigationId: id } },
      })
      if (!data) fail(response.status, error)
      return data
    },
    async getDemoStatus() {
      const response = await fetchImpl('/api/v1/demo/status', { headers: authHeaders, credentials: 'same-origin' })
      if (!response.ok) fail(response.status, await response.json().catch(() => undefined), response.headers.get('Retry-After') ?? undefined)
      const value: unknown = await response.json()
      if (!isDemoStatus(value)) throw new ApiRequestError(502, 'INVALID_DEMO_STATUS', 'The demo status response is incomplete.')
      return value
    },
    async resetDemoSession() {
      const response = await fetchImpl('/api/v1/demo/session/reset', { method: 'POST', headers: authHeaders, credentials: 'same-origin' })
      const body: unknown = response.status === 204 ? undefined : await response.json().catch(() => undefined)
      const code = typeof body === 'object' && body !== null && 'code' in body && typeof body.code === 'string' ? body.code : undefined
      const retryAfter = response.headers.get('Retry-After') ?? undefined
      return { status: response.status, ...(code ? { code } : {}), ...(retryAfter ? { retryAfter } : {}) }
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
    && Number.isInteger(status.runs_per_hour)
    && (status.guest ? Number.isInteger(status.runs_left_this_hour) : status.runs_left_this_hour === undefined || Number.isInteger(status.runs_left_this_hour))
    && Number.isInteger(status.active_runs)
    && Number.isInteger(status.max_active_runs)
    && typeof status.kill_switch === 'boolean'
}

export function sourceFromEnv(env: Record<string, string | undefined> = import.meta.env): DataSource {
  return env.VITE_DATA_SOURCE === 'live'
    ? liveSource(createApiClient(env.VITE_TM_TOKEN), { token: env.VITE_TM_TOKEN })
    : fixtureSource()
}
