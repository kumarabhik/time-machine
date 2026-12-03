import { useEffect, useState } from 'react'

import { PROJECT_ID } from '../../api/client'
import { useDataSource } from '../../api/dataSourceCtx'
import type { SourceKind } from '../../api/source'
import { AutoInvestigationPanel } from './AutoInvestigationPanel'
import { liveEvaluationApi, metricName, type EvaluationApi, type EvaluationSummary } from './evaluationApi'

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; summary: EvaluationSummary }

/** The evaluation dashboard (P2-19, design §23.2), for the current data source. */
export function EvaluationPage({ api }: { api?: EvaluationApi }) {
  const source = useDataSource()
  return <EvaluationView sourceKind={source.kind} projectId={PROJECT_ID} api={api} />
}

type Props = { sourceKind: SourceKind; projectId: string; api?: EvaluationApi }

/** Metrics computed by the API from stored data. It shows the API's statements as they are. */
export function EvaluationView({ sourceKind, projectId, api = liveEvaluationApi }: Props) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const live = sourceKind === 'live'

  useEffect(() => {
    if (!live) return
    let stop = false
    api.get(projectId).then(
      (summary) => !stop && setLoad({ kind: 'ready', summary }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: err instanceof Error ? err.message : String(err) }),
    )
    return () => {
      stop = true
    }
  }, [api, projectId, live])

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="evaluation-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Evaluation · design §23.2</p>
        <h1 id="evaluation-title" className="courtroom-heading text-4xl">What the record shows</h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          Computed from this project's stored investigations. Rates are k of n with an exact 95% interval; durations give
          the median, minimum and maximum; replay and live are never pooled. A metric the data cannot support is listed as
          not measured, never estimated.
        </p>
      </header>
      {!live ? (
        <p className="text-sm text-parchment-dim">The evaluation needs the live API; fixture data has no stored investigations to count.</p>
      ) : load.kind === 'loading' ? (
        <p className="text-sm">Computing the evaluation…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="text-sm">The evaluation could not be read: {load.message}</p>
      ) : (
        <>
          <Summary summary={load.summary} />
          <AutoInvestigationPanel projectId={projectId} />
        </>
      )}
    </section>
  )
}

function Summary({ summary }: { summary: EvaluationSummary }) {
  return (
    <div className="space-y-6 text-sm">
      <p>
        {summary.investigations} investigations in {summary.project_id}, computed {summary.generated_at}.
      </p>
      <table className="courtroom-panel w-full text-left" aria-label="Rates">
        <thead>
          <tr>
            <th className="p-2">Metric</th>
            <th className="p-2">Mode</th>
            <th className="p-2">Result</th>
          </tr>
        </thead>
        <tbody>
          {summary.rates.map((r) => (
            <tr key={`${r.metric}-${r.mode}`}>
              <td className="p-2">{metricName(r.metric)}</td>
              <td className="p-2 font-mono">{r.mode}</td>
              <td className="p-2 font-mono">{r.statement}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <table className="courtroom-panel w-full text-left" aria-label="Durations and requests">
        <thead>
          <tr>
            <th className="p-2">Metric</th>
            <th className="p-2">Mode</th>
            <th className="p-2">Result</th>
          </tr>
        </thead>
        <tbody>
          {summary.distributions.map((d) => (
            <tr key={`${d.metric}-${d.mode}`}>
              <td className="p-2">{metricName(d.metric)}</td>
              <td className="p-2 font-mono">{d.mode}</td>
              <td className="p-2 font-mono">{d.statement}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <section className="courtroom-panel p-4" aria-labelledby="not-measured-title">
        <h2 id="not-measured-title" className="courtroom-heading text-xl">Not measured</h2>
        <ul className="mt-2 list-disc space-y-1 pl-5" aria-label="Not measured">
          {summary.not_measured.map((g) => (
            <li key={g.metric}>
              <strong>{metricName(g.metric)}:</strong> {g.reason}
            </li>
          ))}
        </ul>
      </section>
      <section className="courtroom-panel p-4" aria-labelledby="caveats-title">
        <h2 id="caveats-title" className="courtroom-heading text-xl">How to read these numbers</h2>
        <ul className="mt-2 list-disc space-y-1 pl-5">
          {summary.caveats.map((c) => (
            <li key={c}>{c}</li>
          ))}
        </ul>
      </section>
    </div>
  )
}
