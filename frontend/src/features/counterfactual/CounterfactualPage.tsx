import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import type { ResultsBundle, Trial } from '../../api/source'
import { useAsync } from '../../api/useAsync'
import { Empty, ErrorState, Loading } from '../../components/States'
import { ProvenanceLegend } from '../../components/ProvenanceBadge'
import { shortSha } from '../../lib/format'
import { BisectPanel } from '../bisect/BisectPanel'
import { HoldoutSummary, NonHoldoutExecutions, RunEvidence } from './RunEvidence'
import { isHoldoutOnlyRun } from './runEvidenceUtils'
import './courtroom.css'

const timelines = [
  { type: 'PREVIOUS_COMMIT', title: 'Previous commit', role: 'Previous compatible version' },
  { type: 'BASELINE', title: 'Failing commit', role: 'Original failure' },
  { type: 'CANDIDATE', title: 'Candidate patch', role: 'Proposed repair' },
] as const

/** Three observed timelines for the same scenario and initial fixture (§33.16). */
export function CounterfactualPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const state = useAsync(async () => {
    const [results, trial] = await Promise.all([source.getResults(id), source.getTrial(id)])
    return { results, trial }
  }, [source, id])

  if (state.status === 'loading') return <Loading what="counterfactual results" />
  if (state.status === 'error') return <ErrorState error={state.error} />
  if (state.data.results.runs.length === 0) return <Empty>No timeline runs are available for this investigation.</Empty>

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="counterfactual-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Counterfactual explorer · Investigation {id}</p>
        <h1 id="counterfactual-title" className="courtroom-heading text-4xl">
          One scenario, three timelines
        </h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          Compare the previous commit, the failing commit, and the candidate patch. The result cards show
          trusted runner observations; a previous version that passes supports a regression, but does not
          identify the exact cause.
        </p>
      </header>

      <p className="courtroom-panel p-4 text-sm" role="note">
        <strong>Fixture evidence:</strong> each run displays the fixture digest reported by the API.
        Missing digests are marked as not reported and are not inferred from the trial design.
      </p>

      <div className="grid gap-4 lg:grid-cols-3" role="group" aria-label="Counterfactual timelines">
        {timelines.map((timeline) => {
          const runs = timeline.type === 'CANDIDATE'
            ? lastAttemptReplayRun(state.data.results, state.data.trial)
            : state.data.results.runs.filter((run) => run.run_type === timeline.type && !isHoldoutOnlyRun(run))
          return (
            <section key={timeline.type} className="courtroom-panel min-w-0 p-4" aria-labelledby={`timeline-${timeline.type}`}>
              <p className="courtroom-eyebrow">{timeline.role}</p>
              <h2 id={`timeline-${timeline.type}`} className="courtroom-heading mt-1 text-2xl">
                {timeline.title}
              </h2>
              {runs.length === 0 ? (
                <p className="mt-4 rounded border border-parchment-dim/40 p-3 text-sm" role="status">
                  ○ {timeline.type === 'CANDIDATE' ? 'No R0 replay run recorded for the last attempt.' : 'No run recorded'}
                </p>
              ) : (
                <ol className="mt-4 space-y-3" aria-label={`${timeline.title} runs`}>
                  {runs.map((run) => (
                    <li key={run.id} className="rounded border border-parchment-dim/30 bg-night/60 p-3">
                      <p className="flex items-center gap-2 text-sm">
                        <RunStatus status={run.status} />
                      </p>
                      <dl className="mt-3 space-y-2 text-xs">
                        <div>
                          <dt className="text-parchment-dim">Commit</dt>
                          <dd className="font-mono" title={run.commit_sha ?? 'Not recorded'}>
                            {run.commit_sha ? shortSha(run.commit_sha) : 'Not recorded'}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-parchment-dim">Observed response</dt>
                          <dd className="font-mono">
                            {run.outcome?.http_status ?? 'No status'} · {run.outcome?.outcome_class ?? 'No outcome'}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-parchment-dim">Failure signature</dt>
                          <dd>{run.outcome?.reproduction_status ?? 'Not reported'}</dd>
                        </div>
                      </dl>
                      {run.outcome?.signature_diff && run.outcome.signature_diff.length > 0 && (
                        <details className="mt-3 text-xs">
                          <summary className="cursor-pointer">Signature differences</summary>
                          <ul className="mt-2 list-disc pl-5">
                            {run.outcome.signature_diff.map((item) => <li key={item}>{item}</li>)}
                          </ul>
                        </details>
                      )}
                      <NonHoldoutExecutions executions={run.executions ?? []} />
                      <RunEvidence run={run} />
                    </li>
                  ))}
                </ol>
              )}
            </section>
          )
        })}
      </div>

      <HoldoutSummary runs={state.data.results.runs} />

      <BisectPanel investigationId={id} sourceKind={source.kind} />

      <ProvenanceLegend />
      <p className="text-sm">
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/split-timeline`}>
          Compare the original and patched runs
        </Link>
      </p>
      <p className="text-sm">
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/verdict`}>
          Read the plain-English case report
        </Link>
      </p>
    </section>
  )
}

function lastAttemptReplayRun(results: ResultsBundle, trial: Trial): ResultsBundle['runs'] {
  const lastAttempt = trial.attempts?.reduce<Trial['attempts'][number] | undefined>(
    (latest, attempt) => !latest || attempt.attempt_number > latest.attempt_number ? attempt : latest,
    undefined,
  )
  if (!lastAttempt) return []
  return results.runs.filter((run) =>
    run.run_type === 'CANDIDATE' &&
    run.patch_id === lastAttempt.patch_id &&
    run.executions?.some((execution) => execution.suite === 'replay' && execution.case_id === 'R0'),
  )
}

function RunStatus({ status }: { status: ResultsBundle['runs'][number]['status'] }) {
  return <span data-state-badge role="status">{status === 'COMPLETED' ? '✓ Run completed' : `○ Run ${status.toLowerCase()}`}</span>
}
