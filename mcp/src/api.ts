import { randomUUID } from 'node:crypto'

export interface ApiOptions {
  baseUrl: string
  projectId: string
  token?: string
  fetcher?: typeof fetch
}

export type InvestigationMode = 'reproduce_and_repair' | 'reproduce_only'

export class TimeMachineApi {
  readonly #baseUrl: URL
  readonly #projectId: string
  readonly #token: string | undefined
  readonly #fetcher: typeof fetch

  constructor(options: ApiOptions) {
    this.#baseUrl = new URL(options.baseUrl)
    if (this.#baseUrl.protocol !== 'http:' && this.#baseUrl.protocol !== 'https:') {
      throw new Error('Time Machine API URL must use HTTP or HTTPS.')
    }
    this.#projectId = options.projectId
    this.#token = options.token
    this.#fetcher = options.fetcher ?? fetch
  }

  listIncidents(projectId = this.#projectId): Promise<unknown> {
    return this.#request(`/projects/${encodeURIComponent(projectId)}/incidents`)
  }

  getIncident(incidentId: string): Promise<unknown> {
    return this.#request(`/incidents/${encodeURIComponent(incidentId)}`)
  }

  startInvestigation(incidentId: string, mode: InvestigationMode): Promise<unknown> {
    return this.#request(`/incidents/${encodeURIComponent(incidentId)}/investigations`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Idempotency-Key': `mcp-${randomUUID()}`,
      },
      body: JSON.stringify({ mode, max_patch_attempts: 3, allow_approximate_replay: false }),
    })
  }

  getInvestigation(investigationId: string): Promise<unknown> {
    return this.#request(`/investigations/${encodeURIComponent(investigationId)}`)
  }

  getResults(investigationId: string): Promise<unknown> {
    return this.#request(`/investigations/${encodeURIComponent(investigationId)}/results`)
  }

  getTrial(investigationId: string): Promise<unknown> {
    return this.#request(`/investigations/${encodeURIComponent(investigationId)}/trial`)
  }

  getReport(investigationId: string): Promise<unknown> {
    return this.#request(`/investigations/${encodeURIComponent(investigationId)}/report`)
  }

  async #request(path: string, init: RequestInit = {}): Promise<unknown> {
    const headers = new Headers(init.headers)
    headers.set('Accept', 'application/json')
    if (this.#token) headers.set('Authorization', `Bearer ${this.#token}`)
    const url = new URL(path.replace(/^\//, ''), this.#baseUrl.href.endsWith('/') ? this.#baseUrl : `${this.#baseUrl.href}/`)
    let response: Response
    try {
      response = await this.#fetcher(url, { ...init, headers, signal: AbortSignal.timeout(10_000) })
    } catch {
      throw new Error(`Time Machine API request failed: ${init.method ?? 'GET'} ${url.pathname}.`)
    }
    if (!response.ok) {
      throw new Error(`Time Machine API returned HTTP ${response.status} for ${init.method ?? 'GET'} ${url.pathname}.`)
    }
    try {
      return await response.json() as unknown
    } catch {
      throw new Error(`Time Machine API returned invalid JSON for ${init.method ?? 'GET'} ${url.pathname}.`)
    }
  }
}

export function apiFromEnvironment(fetcher?: typeof fetch): TimeMachineApi {
  const baseUrl = process.env.TM_API_BASE_URL ?? 'http://127.0.0.1:18080/api/v1'
  const projectId = process.env.TM_PROJECT_ID ?? 'prj_demo'
  const token = process.env.TM_API_TOKEN
  return new TimeMachineApi({ baseUrl, projectId, ...(token ? { token } : {}), ...(fetcher ? { fetcher } : {}) })
}
