// Typed API client generated from contracts/openapi.yaml (design doc §30.3: contracts first).
// Regenerate types with `npm run gen:api` or scripts/gen-contracts.sh. Never hand-edit schema.d.ts.
import createClient from 'openapi-fetch'

import type { components, paths } from './schema'

export type Incident = components['schemas']['Incident']
export type TimelineItem = components['schemas']['TimelineItem']
export type TimelinePage = components['schemas']['TimelinePage']
export type EvidenceEvent = components['schemas']['EvidenceEvent']
export type ApiError = components['schemas']['Error']
export type FeasibilityReport = components['schemas']['FeasibilityReport']
export type Investigation = components['schemas']['Investigation']
export type InputStatus = components['schemas']['InputStatus']

export const PROJECT_ID = 'prj_demo'

/** baseUrl is relative in the browser (Vite proxies /api to the Go API); tests pass an absolute URL. */
export function createApiClient(token: string | undefined, fetchImpl?: typeof fetch, baseUrl = '/api/v1') {
  return createClient<paths>({
    baseUrl,
    headers: token ? { Authorization: `Bearer ${token}` } : {},
    ...(fetchImpl ? { fetch: fetchImpl } : {}),
  })
}

export type ApiClient = ReturnType<typeof createApiClient>
