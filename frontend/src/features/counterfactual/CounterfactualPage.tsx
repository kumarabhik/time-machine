import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import {
  endpointUnderConstructionMessage,
  isEndpointUnderConstruction,
  type ResultsBundle,
} from '../../api/source'
import { useAsync } from '../../api/useAsync'
import { Empty, ErrorState, Loading } from '../../components/States'
import { ProvenanceLegend } from '../../components/ProvenanceBadge'
import { shortSha } from '../../lib/format'
import './courtroom.css'

const timelines = [
  { type: 'PREVIOUS_COMMIT', title: 'Previous commit', role: 'Previous compatible version' },
  { type: 'BASELINE', title: 'Failing commit', role: 'Original failure' },
  { type: 'CANDIDATE', title: 'Candidate patch', role: 'Proposed repair' },
] as const

const statePresentation = {
  PASS: { icon: '✓', word: 'Pass' },
  FAIL: { icon: '×', word: 'Fail' },
  MISSING: { icon: '○', word: 'Missing evidence' },
  ERROR: { icon: '!', word: 'Error' },
} as const

/** Three observed timelines for the same scenario and initial fixture (§33.16). */
export function CounterfactualPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const state = useAsync(() => source.getResults(id), [source, id])

  if (state.status === 'loading') return <Loading what="counterfactual results" />
  if (state.status === 'error') {
    return isEndpointUnderConstruction(state.error) ? (
      <p role="status" className="courtroom-panel p-4 text-sm text-parchment-dim">
        {endpointUnderConstructionMessage}
      </p>
    ) : <ErrorState error={state.error} />
  }
  if (state.data.runs.length === 0) return <Empty>No timeline runs are available for this investigation.</Empty>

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
        <strong>Design controls:</strong> the same scenario and initial fixture are compared; the code
        timeline is the changed factor. The current results API does not expose a per-run fixture digest,
        so this screen does not claim run-level equality beyond the trial design.
      </p>

      <div className="grid gap-4 lg:grid-cols-3" role="group" aria-label="Counterfactual timelines">
        {timelines.map((timeline) => {
          const runs = state.data.runs.filter((run) => run.run_type === timeline.type)
          return (
            <section key={timeline.type} className="courtroom-panel min-w-0 p-4" aria-labelledby={`timeline-${timeline.type}`}>
              <p className="courtroom-eyebrow">{timeline.role}</p>
              <h2 id={`timeline-${timeline.type}`} className="courtroom-heading mt-1 text-2xl">
                {timeline.title}
              </h2>
              {runs.length === 0 ? (
                <p className="mt-4 rounded border border-parchment-dim/40 p-3 text-sm" role="status">
                  ○ No run recorded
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
                      {run.executions && run.executions.length > 0 && (
                        <div className="mt-3 border-t border-parchment-dim/20 pt-3">
                          <h3 className="text-xs font-semibold">Case observations</h3>
                          <ul className="mt-2 space-y-1">
                            {run.executions.map((execution) => (
                              <li key={`${execution.case_id}-${execution.repeat_no}`} className="flex gap-2">
                                <StatusMark state={execution.state} />
                                <span className="font-mono">{execution.case_id}</span>
                                <span>repeat {execution.repeat_no}</span>
                                <span className="text-parchment-dim">{execution.outcome_class}</span>
                              </li>
                            ))}
                          </ul>
                        </div>
                      )}
                    </li>
                  ))}
                </ol>
              )}
            </section>
          )
        })}
      </div>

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

function RunStatus({ status }: { status: ResultsBundle['runs'][number]['status'] }) {
  return <span data-state-badge role="status">{status === 'COMPLETED' ? '✓ Run completed' : `○ Run ${status.toLowerCase()}`}</span>
}

function StatusMark({ state }: { state: keyof typeof statePresentation }) {
  const presentation = statePresentation[state]
  return (
    <span data-state-badge className="inline-flex items-center gap-1" aria-label={presentation.word}>
      <span aria-hidden="true">{presentation.icon}</span>
      <span>{presentation.word}</span>
    </span>
  )
}
