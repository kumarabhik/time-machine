import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import { useAsync } from '../../api/useAsync'
import { ProvenanceLegend } from '../../components/ProvenanceBadge'
import { ErrorState, Loading } from '../../components/States'
import { verdictCopy } from '../../lib/verdictCopy'
import './courtroom.css'

const dimensionLabels = [
  ['Investigation', 'investigation_status'],
  ['Baseline reproduction', 'reproduction_status'],
  ['Replay fidelity', 'replay_fidelity'],
  ['Causal confidence', 'causal_confidence'],
  ['Infrastructure', 'infrastructure_status'],
  ['Human decision', 'human_decision'],
] as const

/** Verdict page wired to the deterministic report endpoint and plain-English copy. */
export function VerdictPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const state = useAsync(() => source.getReport(id), [source, id])

  if (state.status === 'loading') return <Loading what="case report" />
  if (state.status === 'error') return <ErrorState error={state.error} />

  const report = state.data
  const verdict = report.dimensions.candidate_verdict
  const copy = verdictCopy[verdict]

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="verdict-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Case report · Investigation {id}</p>
        <p className="text-xs text-parchment-dim">Deterministic Judge result</p>
        <div className={`courtroom-panel flex items-start gap-4 p-5 verdict-tone-${copy.tone}`}>
          <span className="text-3xl" aria-hidden="true">{copy.icon}</span>
          <div>
            <h1 id="verdict-title" className="courtroom-heading text-3xl">{copy.headline}</h1>
            <p className="mt-2 max-w-3xl text-sm leading-6">{copy.meaning}</p>
          </div>
        </div>
      </header>

      {report.scope_statement && (
        <section className="courtroom-panel p-4" aria-labelledby="scope-title">
          <h2 id="scope-title" className="courtroom-heading text-xl">What this result covers</h2>
          <p className="mt-2 text-sm">{report.scope_statement}</p>
        </section>
      )}

      <section className="courtroom-panel p-4" aria-labelledby="dimensions-title">
        <h2 id="dimensions-title" className="courtroom-heading text-xl">Evidence status</h2>
        <dl className="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {dimensionLabels.map(([label, key]) => (
            <div key={key} className="rounded border border-parchment-dim/20 p-3">
              <dt className="text-xs text-parchment-dim">{label}</dt>
              <dd className="mt-1 font-mono text-sm">{report.dimensions[key]}</dd>
            </div>
          ))}
        </dl>
        {report.root_cause && (
          <div className="mt-4 border-t border-parchment-dim/20 pt-4">
            <h3 className="text-sm font-semibold">Reported root cause</h3>
            <p className="mt-1 text-sm">{report.root_cause}</p>
            <p className="mt-2 text-xs text-parchment-dim">
              Agent explanations support the record; only the deterministic Judge issues the verdict.
            </p>
          </div>
        )}
      </section>

      <section className="courtroom-panel p-4" aria-labelledby="ledger-title">
        <h2 id="ledger-title" className="courtroom-heading text-xl">Evidence ledger</h2>
        {report.ledger.length === 0 ? (
          <p className="mt-3 text-sm text-parchment-dim">No ledger entries are available in this report.</p>
        ) : (
          <div className="mt-3 overflow-x-auto">
            <table className="w-full min-w-[36rem] text-left text-sm">
              <caption className="sr-only">Expected and observed evidence for each check</caption>
              <thead className="text-xs text-parchment-dim">
                <tr>
                  <th scope="col" className="py-2">Evidence</th>
                  <th scope="col">Source</th>
                  <th scope="col">Result</th>
                  <th scope="col">Expected</th>
                  <th scope="col">Observed</th>
                </tr>
              </thead>
              <tbody>
                {report.ledger.map((entry) => (
                  <tr key={entry.id} className="border-t border-parchment-dim/20 align-top">
                    <th scope="row" className="py-2 font-mono font-normal">{entry.id}</th>
                    <td className="py-2">{entry.source}</td>
                    <td className="py-2 font-mono">{entry.result}</td>
                    <td className="py-2">{entry.expected ?? 'Not recorded'}</td>
                    <td className="py-2">{entry.observed ?? 'Not recorded'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {report.limitations && report.limitations.length > 0 && (
        <section className="courtroom-panel p-4" aria-labelledby="limitations-title">
          <h2 id="limitations-title" className="courtroom-heading text-xl">Limitations</h2>
          <ul className="mt-2 list-disc space-y-1 pl-5 text-sm">
            {report.limitations.map((limitation) => <li key={limitation}>{limitation}</li>)}
          </ul>
        </section>
      )}

      <p className="rounded border border-candle/50 p-3 text-sm">
        Production deployment: <strong>{report.production_deployment ?? 'Not reported'}</strong>
      </p>
      <ProvenanceLegend />
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/counterfactual`}>
        Compare the three timelines
      </Link>
    </section>
  )
}
