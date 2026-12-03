import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type DependencyGraph = components['schemas']['DependencyGraph']
export type TraceList = components['schemas']['TraceList']
export type Trace = components['schemas']['Trace']

/** The explorer endpoints; injectable so tests never reach a server. Errors carry the API's code. */
export interface ExplorerApi {
  graph(projectId: string): Promise<DependencyGraph>
  traces(projectId: string): Promise<TraceList>
  trace(projectId: string, traceId: string): Promise<Trace>
}

function failure(status: number, error: unknown): Error {
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

const client = () => createApiClient(import.meta.env.VITE_TM_TOKEN)

export const liveExplorerApi: ExplorerApi = {
  async graph(projectId) {
    const { data, error, response } = await client().GET('/projects/{projectId}/dependency-graph', { params: { path: { projectId } } })
    if (data) return data
    throw failure(response.status, error)
  },
  async traces(projectId) {
    const { data, error, response } = await client().GET('/projects/{projectId}/traces', { params: { path: { projectId }, query: { limit: 20 } } })
    if (data) return data
    throw failure(response.status, error)
  },
  async trace(projectId, traceId) {
    const { data, error, response } = await client().GET('/projects/{projectId}/traces/{traceId}', { params: { path: { projectId, traceId } } })
    if (data) return data
    throw failure(response.status, error)
  },
}
