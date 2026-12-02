import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'

export type ReproductionTrial = components['schemas']['ReproductionTrial']
export type ReproductionRate = components['schemas']['ReproductionRate']
type RunStatus = components['schemas']['ReproductionTrialRun']['status']
type Classification = NonNullable<ReproductionTrial['classification']>

/** The API calls of the reproduction-trials screen. Errors are Errors whose message is shown. */
export interface ReproductionApi {
  list(investigationId: string): Promise<ReproductionTrial[]>
  start(investigationId: string, runs: number): Promise<ReproductionTrial>
}

function failure(status: number, error: unknown): Error {
  const detail =
    error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String((error as { message?: unknown }).message)}` : 'no details'
  return new Error(`HTTP ${status} (${detail})`)
}

/** The live API. Replays start only from an explicit button press. */
export const liveReproductionApi: ReproductionApi = {
  async list(investigationId) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.GET('/investigations/{investigationId}/reproduction-trials', {
      params: { path: { investigationId } },
    })
    if (data) return data.items
    throw failure(response.status, error)
  },
  async start(investigationId, runs) {
    const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
    const { data, error, response } = await client.POST('/investigations/{investigationId}/reproduction-trials', {
      params: { path: { investigationId } },
      body: { runs },
    })
    if (data) return data
    throw failure(response.status, error)
  },
}

export const MIN_RUNS = 2
export const MAX_RUNS = 10
export const MAX_TRIALS = 3

function pct(v: number): string {
  return `${Math.round(v * 1000) / 10}%`
}

/** "2 of 3 runs reproduced (95% interval 9.4% to 99.2%)": a rate is always k of n with its interval (§35.4). */
export function rateText(rate: ReproductionRate | undefined): string {
  if (!rate) return 'No run produced an observation'
  return `${rate.reproduced} of ${rate.observed} runs reproduced (95% interval ${pct(rate.lower)} to ${pct(rate.upper)})`
}

export const runCopy: Record<RunStatus, { icon: string; word: string }> = {
  QUEUED: { icon: '…', word: 'Waiting' },
  MATCHED: { icon: '✖', word: 'Reproduced' },
  MISMATCHED: { icon: '○', word: 'Not reproduced' },
  AMBIGUOUS: { icon: '?', word: 'Ambiguous (counted as not reproduced)' },
  ERROR: { icon: '⚠', word: 'Could not run' },
}

export const classificationCopy: Record<Classification, { icon: string; word: string }> = {
  REPRODUCED_EVERY_RUN: { icon: '✖', word: 'Reproduced in every run' },
  INTERMITTENT: { icon: '◐', word: 'Intermittent' },
  NOT_REPRODUCED: { icon: '○', word: 'Not reproduced' },
  UNDETERMINED: { icon: '⚠', word: 'Undetermined' },
}
