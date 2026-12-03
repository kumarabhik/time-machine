import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type LedgerVerification = components['schemas']['LedgerVerification']
export type LedgerAnchor = components['schemas']['LedgerAnchor']

/** The ledger endpoints; injectable so tests never reach a server. Errors carry the API's code. */
export type LedgerApi = {
  verify: (investigationId: string) => Promise<LedgerVerification>
  anchor: (investigationId: string) => Promise<LedgerAnchor>
}

function failure(status: number, error: unknown): Error {
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

export const ledgerApiLive: LedgerApi = {
  async verify(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/ledger/verification', {
      params: { path: { investigationId } },
    })
    if (data) return data
    throw failure(response.status, error)
  },
  async anchor(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/ledger/anchor', {
      params: { path: { investigationId } },
    })
    if (data) return data
    throw failure(response.status, error)
  },
}
