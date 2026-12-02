import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type Branch = components['schemas']['Branch']
export type CreateBranchRequest = components['schemas']['CreateBranchRequest']

/** The API calls of the branching-timelines screen. Errors are Errors whose message is shown. */
export interface BranchApi {
  list(investigationId: string): Promise<Branch[]>
  create(investigationId: string, body: CreateBranchRequest): Promise<Branch>
}

function failure(status: number, error: unknown): Error {
  const detail =
    error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

/** The live API. Replays are started only by an explicit button press. */
export const liveBranchApi: BranchApi = {
  async list(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/branches', {
      params: { path: { investigationId } },
    })
    if (data) return data.items
    throw failure(response.status, error)
  },
  async create(investigationId, body) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/branches', {
      params: { path: { investigationId } },
      body,
    })
    if (data) return data
    throw failure(response.status, error)
  },
}

/** "Commit f7f87e9" or "Request: path /x, body {...}": the one factor the branch changes. */
export function describeDelta(branch: Branch): string {
  const delta = branch.delta as { commit_sha?: string; request_override?: { path?: string; headers?: Record<string, string>; body?: unknown } }
  if (branch.kind === 'COMMIT') return `Commit ${(delta.commit_sha ?? '').slice(0, 7)}`
  const o = delta.request_override ?? {}
  const parts: string[] = []
  if (o.path) parts.push(`path ${o.path}`)
  if (o.headers) parts.push(`headers ${Object.keys(o.headers).join(', ')}`)
  if (o.body !== undefined) parts.push(`body ${JSON.stringify(o.body)}`)
  return `Request: ${parts.join(', ')}`
}

export const comparisonCopy: Record<NonNullable<Branch['result']>['comparison'], { icon: string; text: string }> = {
  SAME_FAILURE: { icon: '✖', text: 'Same failure. Changing this factor did not matter.' },
  FAILURE_GONE: {
    icon: '✔',
    text: 'The failure did not happen with this change. This supports that the changed factor matters; it does not by itself prove the cause.',
  },
  DIFFERENT_FAILURE: { icon: '⚠', text: 'A different failure occurred. No conclusion about the original failure.' },
  NOT_RUN: { icon: '○', text: 'Not run. The evidence cannot decide.' },
}

export const statusCopy: Record<Branch['status'], string> = {
  QUEUED: 'Waiting for a worker',
  RUNNING: 'Replaying',
  COMPLETED: 'Replayed',
  INCOMPATIBLE: 'Not comparable',
  FAILED: 'The replay failed',
}

export const MAX_BRANCHES = 5

export function isPending(branch: Branch): boolean {
  return branch.status === 'QUEUED' || branch.status === 'RUNNING'
}
