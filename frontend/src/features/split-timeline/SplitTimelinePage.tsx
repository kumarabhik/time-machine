import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import {
  endpointUnderConstructionMessage,
  isEndpointUnderConstruction,
  type ResultsBundle,
} from '../../api/source'
import { useAsync } from '../../api/useAsync'
import { Empty, ErrorState, Loading } from '../../components/States'
import { shortSha } from '../../lib/format'
import '../counterfactual/courtroom.css'

const runTypes = [
  { type: 'BASELINE', title: 'Original run', description: 'Failing commit before the patch' },
  { type: 'CANDIDATE', title: 'Patched run', description: 'Candidate patch on the same investigation' },
] as const

/** Original and patched replay observations from the results contract (U05, §28.6). */
export function SplitTimelinePage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const state = useAsync(() => source.getResults(id), [source, id])

  if (state.status === 'loading') return <Loading what="split timeline results" />
  if (state.status === 'error') {
    return isEndpointUnderConstruction(state.error) ? (
      <p role="status" className="courtroom-panel p-4 text-sm text-parchment-dim">
        {endpointUnderConstructionMessage}
      </p>
    ) : <ErrorState error={state.error} />
  }
  if (state.data.runs.length === 0) return <Empty>No original or patched runs are available.</Empty>

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="split-timeline-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Split timeline · Investigation {id}</p>
        <h1 id="split-timeline-title" className="courtroom-heading text-4xl">
          Original and patched runs
        </h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          Compare trusted replay observations for the baseline and candidate. The API currently does not
          report a fixture digest, row diff, or mock-call trace, so this view identifies those gaps instead
          of inferring them from other observations.
        </p>
      </header>

      <div className="grid gap-4 lg:grid-cols-2" role="group" aria-label="Original and patched runs">
        {runTypes.map((timeline) => {
          const runs = state.data.runs.filter((run) => run.run_type === timeline.type)
          return (
            <section
              key={timeline.type}
              className="courtroom-panel min-w-0 space-y-4 p-4"
              aria-labelledby={`split-${timeline.type}`}
            >
              <header>
                <p className="courtroom-eyebrow">{timeline.description}</p>
                <h2 id={`split-${timeline.type}`} className="courtroom-heading mt-1 text-2xl">
                  {timeline.title}
                </h2>
              </header>
              {runs.length === 0 ? (
                <p className="rounded border border-parchment-dim/40 p-3 text-sm" role="status">
                  No {timeline.title.toLowerCase()} is recorded.
                </p>
              ) : (
                runs.map((run) => <RunCard key={run.id} run={run} />)
              )}
            </section>
          )
        })}
      </div>

      <p className="courtroom-panel p-4 text-sm" role="note">
        The service runs both timelines under the same fixture design. This response does not expose a
        fixture identifier, so equality cannot be independently confirmed in this screen.
      </p>
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/verdict`}>
        Read the case report
      </Link>
    </section>
  )
}

function RunCard({ run }: { run: ResultsBundle['runs'][number] }) {
  return (
    <article className="rounded border border-parchment-dim/30 bg-night/60 p-3" aria-label={`${run.run_type} observation`}>
      <dl className="space-y-3 text-sm">
        <div>
          <dt className="text-xs text-parchment-dim">Run status</dt>
          <dd data-state-badge role="status">{run.status}</dd>
        </div>
        <div>
          <dt className="text-xs text-parchment-dim">Trusted outcome class</dt>
          <dd className="font-mono">{run.outcome?.outcome_class ?? 'Not reported'}</dd>
        </div>
        <div>
          <dt className="text-xs text-parchment-dim">HTTP status</dt>
          <dd className="font-mono">{run.outcome?.http_status ?? 'Not reported'}</dd>
        </div>
        <div>
          <dt className="text-xs text-parchment-dim">Commit</dt>
          <dd className="font-mono" title={run.commit_sha ?? 'Not recorded'}>
            {run.commit_sha ? shortSha(run.commit_sha) : 'Not recorded'}
          </dd>
        </div>
        <EvidenceList title="Trusted outcome signature differences" values={run.outcome?.signature_diff ?? []} />
        <EvidenceList
          title="Case failures"
          values={run.executions?.flatMap((execution) => execution.failures ?? []) ?? []}
        />
      </dl>
      <div className="mt-4 grid gap-3 border-t border-parchment-dim/20 pt-3 sm:grid-cols-2">
        <UnavailableEvidence label="Row diff" />
        <UnavailableEvidence label="Mock calls" />
      </div>
    </article>
  )
}

function EvidenceList({ title, values }: { title: string; values: string[] }) {
  return (
    <div>
      <dt className="text-xs text-parchment-dim">{title}</dt>
      <dd>
        {values.length === 0 ? (
          <span>Not reported</span>
        ) : (
          <ul className="list-disc pl-5">
            {values.map((value, index) => <li key={`${value}-${index}`}>{value}</li>)}
          </ul>
        )}
      </dd>
    </div>
  )
}

function UnavailableEvidence({ label }: { label: string }) {
  return (
    <section aria-label={label}>
      <h3 className="text-xs text-parchment-dim">{label}</h3>
      <p role="status" className="mt-1 text-sm">Not included in the current results response.</p>
    </section>
  )
}
