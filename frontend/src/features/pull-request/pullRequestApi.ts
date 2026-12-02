import { createApiClient } from '../../api/client'
import type { components } from '../../api/schema'
import type { Trial } from '../../api/source'

export type PullRequestPlan = components['schemas']['PullRequestPlan']

/** Asks the API for a dry-run pull request of one patch. Throws an Error whose message is shown. */
export type RequestDryRun = (patchId: string) => Promise<PullRequestPlan>

/** The live API call: always a dry run from the UI, so nothing ever leaves the machine from here. */
export const requestDryRunFromApi: RequestDryRun = async (patchId) => {
  const client = createApiClient(import.meta.env.VITE_TM_TOKEN)
  const { data, error, response } = await client.POST('/patches/{patchId}/pull-request', {
    params: { path: { patchId } },
    body: { dry_run: true },
  })
  if (data) return data
  const detail = error && typeof error === 'object' && 'code' in error ? `${String(error.code)}: ${String(error.message)}` : 'no details'
  throw new Error(`HTTP ${response.status} (${detail})`)
}

/** The PROVEN attempt's patch, read from the trial (the last attempt the Judge judged PROVEN). */
export function provenPatchId(trial: Trial | undefined): string | undefined {
  const attempts = [...(trial?.attempts ?? [])].reverse()
  return attempts.find((attempt) => attempt.verdict?.verdict === 'PROVEN')?.patch_id
}
