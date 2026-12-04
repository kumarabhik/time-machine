import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import type { Trial } from '../../api/source'
import { useAsync } from '../../api/useAsync'
import { ProvenanceLegend } from '../../components/ProvenanceBadge'
import { ErrorState, Loading } from '../../components/States'
import { plainEnglishReason, verdictCopy } from '../../lib/verdictCopy'
import { JuryPanel } from '../jury/JuryPanel'
import { LedgerIntegrity } from '../ledger/LedgerIntegrity'
import { MutationPanel } from '../mutation/MutationPanel'
import { PullRequestPanel } from '../pull-request/PullRequestPanel'
import './courtroom.css'

const dimensionLabels = [
  ['Investigation', 'investigation_status'],
  ['Baseline reproduction', 'reproduction_status'],
  ['Replay fidelity', 'replay_fidelity'],
  ['Candidate verdict', 'candidate_verdict'],
  ['Causal confidence', 'causal_confidence'],
  ['Infrastructure', 'infrastructure_status'],
  ['Human decision', 'human_decision'],
] as const

/** Verdict page wired to the deterministic report, trial and certificate endpoints. */
export function VerdictPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const reportState = useAsync(() => source.getReport(id), [source, id])
  const trialState = useAsync(() => source.getTrial(id), [source, id])
  const investigationState = useAsync(() => source.getInvestigation(id), [source, id])

  if (reportState.status === 'loading') return <Loading what="case report" />
  if (reportState.status === 'error') return <ErrorState error={reportState.error} />

  const report = reportState.data
  const trial = trialState.status === 'ready' ? trialState.data : undefined
  const verdict = report.dimensions.candidate_verdict
  const copy = verdictCopy[verdict]
  const certificate = asRecord(report.certificate)
  const hashes = asRecord(certificate?.hashes)
  const contractChecks = asRecord(certificate?.contract_checks)
  const forbiddenEdits = stringArray(certificate?.forbidden_edits)
  const literalWarnings = trial ? latestLiteralWarnings(trial) : undefined
  const attemptChecks = trial ? latestAttemptChecks(trial) : undefined
  const defenseFeedback = trial ? latestDefenseFeedback(trial) : undefined
  const repeatPolicy = asRecord(certificate?.repeat_policy)
  const investigationReason = investigationState.status === 'ready'
    && typeof investigationState.data.failure_reason === 'string'
    ? investigationState.data.failure_reason
    : undefined
  const failedCheck = Object.entries(contractChecks ?? {}).find(([, value]) => value === 'ERROR' || value === 'FAIL')
  const verdictReason = verdict === 'GUILTY'
    ? defenseFeedback?.[0]
      ?? investigationReason
      ?? (failedCheck ? `${failedCheck[0]} ${String(failedCheck[1])}` : undefined)
    : investigationReason
      ?? (verdict === 'UNPROVEN' && failedCheck ? `${failedCheck[0]} ${String(failedCheck[1])}` : undefined)
  const showWhy = ['UNRESOLVED', 'FAILED', 'INCONCLUSIVE'].includes(
    investigationState.status === 'ready' ? investigationState.data.state : '',
  ) || verdict === 'UNPROVEN' || verdict === 'GUILTY'

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="verdict-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Case report · Investigation {id}</p>
        <p className="text-xs text-parchment-dim">Deterministic Judge result</p>
        <div className={`courtroom-panel flex items-start gap-4 p-5 verdict-tone-${copy.tone}`}>
          <span className="text-3xl" aria-hidden="true">{copy.icon}</span>
          <div>
            <h1 data-state-badge id="verdict-title" className="courtroom-heading text-3xl">{copy.headline}</h1>
            <p className="mt-2 max-w-3xl text-sm leading-6">{copy.meaning}</p>
          </div>
        </div>
      </header>

      {showWhy && (
        <section className="courtroom-panel p-4" aria-label="Why this verdict">
          <h2 className="courtroom-heading text-xl">Why this verdict</h2>
          <p className="mt-2 text-sm">
            {verdictReason
              ? verdict === 'GUILTY' ? verdictReason : plainEnglishReason(verdictReason)
              : report.limitations?.[0]
                ? `Reported limitation: ${report.limitations[0]}`
                : 'The API report does not include a specific reason code or limitation.'}
          </p>
          {verdict === 'GUILTY' && report.limitations?.[0] && (
            <p className="mt-2 text-xs text-parchment-dim">
              Reported limitation: {report.limitations[0]}
            </p>
          )}
        </section>
      )}

      {report.scope_statement && (
        <section className="courtroom-panel p-4" aria-labelledby="scope-title">
          <h2 id="scope-title" className="courtroom-heading text-xl">What this result covers</h2>
          <p className="mt-2 text-sm">{report.scope_statement}</p>
        </section>
      )}

      <section className="courtroom-panel p-4" aria-labelledby="summary-title">
        <h2 id="summary-title" className="courtroom-heading text-xl">Evidence at a glance</h2>
        <ul className="mt-3 list-disc space-y-2 pl-5 text-sm">
          {[0, 1, 2].map((index) => {
            const entry = report.ledger[index]
            return (
              <li key={entry?.id ?? `missing-${index}`}>
                {entry ? (
                  <><strong>{entry.id} · {entry.source} ({entry.result}):</strong> {entry.observed ?? 'Observation not reported.'}</>
                ) : (
                  <strong>Evidence not recorded for this summary item.</strong>
                )}
              </li>
            )
          })}
        </ul>
      </section>

      <details className="courtroom-panel p-4" aria-label="Evidence dimensions">
        <summary className="cursor-pointer font-semibold">Evidence dimensions</summary>
        <dl className="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {dimensionLabels.map(([label, key]) => (
            <div key={key} className="rounded border border-parchment-dim/20 p-3">
              <dt className="text-xs text-parchment-dim">{label}</dt>
              <dd className="mt-1 font-mono text-sm">{report.dimensions[key]}</dd>
            </div>
          ))}
        </dl>
      </details>

      {report.root_cause && (
        <section className="courtroom-panel p-4" aria-labelledby="root-cause-title">
          <h2 id="root-cause-title" className="courtroom-heading text-xl">Reported root cause</h2>
          <p className="mt-2 text-sm">{report.root_cause}</p>
          <p className="mt-2 text-xs text-parchment-dim">
            Agent explanations support the record; only the deterministic Judge issues the verdict.
          </p>
        </section>
      )}

      <section className="courtroom-panel p-4" aria-labelledby="checks-title">
        <h2 id="checks-title" className="courtroom-heading text-xl">Every verification check</h2>
        {contractChecks && Object.keys(contractChecks).length > 0 && (
          <ul className="mt-3 space-y-1 text-sm">
            {Object.entries(contractChecks).sort(([a], [b]) => a.localeCompare(b)).map(([name, value]) => (
              <li data-state-badge key={name}>
                <div className="flex gap-2"><strong>{String(value)}</strong><span>{name}</span></div>
                {typeof asRecord(attemptChecks?.[name])?.detail === 'string' && (
                  <p className="ml-6 text-xs text-parchment-dim">
                    {String(asRecord(attemptChecks?.[name])?.detail)}
                  </p>
                )}
              </li>
            ))}
          </ul>
        )}
        {report.ledger.length === 0 ? (
          <p className="mt-3 text-sm text-parchment-dim">No evidence ledger checks are available in this report.</p>
        ) : (
          <div className="mt-3 overflow-x-auto">
            <table className="w-full min-w-[36rem] text-left text-sm">
              <caption className="sr-only">Expected and observed evidence for every ledger check</caption>
              <thead className="text-xs text-parchment-dim">
                <tr>
                  <th scope="col" className="whitespace-nowrap px-3 py-2">Evidence</th>
                  <th scope="col" className="whitespace-nowrap px-3 py-2">Source</th>
                  <th scope="col" className="whitespace-nowrap px-3 py-2">Result</th>
                  <th scope="col" className="whitespace-nowrap px-3 py-2">Expected</th>
                  <th scope="col" className="whitespace-nowrap px-3 py-2">Observed</th>
                </tr>
              </thead>
              <tbody>
                {report.ledger.map((entry) => (
                  <tr key={entry.id} className="border-t border-parchment-dim/20 align-top">
                    <th scope="row" className="px-3 py-2 font-mono font-normal">{entry.id}</th>
                    <td className="px-3 py-2">{entry.source}</td>
                    <td className="px-3 py-2 font-mono">{entry.result}</td>
                    <td className="px-3 py-2">{entry.expected ?? 'Not recorded'}</td>
                    <td className="px-3 py-2">{entry.observed ?? 'Not recorded'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {verdict === 'GUILTY' && defenseFeedback && defenseFeedback.length > 0 && (
        <section className="courtroom-panel p-4" aria-labelledby="failed-check-details-title">
          <h2 id="failed-check-details-title" className="courtroom-heading text-xl">Observed reasons checks failed</h2>
          <ul className="mt-2 list-disc space-y-2 pl-5 text-sm">
            {defenseFeedback.map((message, index) => <li key={`${index}-${message}`}>{message}</li>)}
          </ul>
        </section>
      )}

      <section className="courtroom-panel p-4" aria-labelledby="rejected-cases-title">
        <h2 id="rejected-cases-title" className="courtroom-heading text-xl">Rejected Prosecutor cases</h2>
        {trialState.status === 'loading' ? (
          <p role="status" className="mt-2 text-sm text-parchment-dim">Loading trial cases…</p>
        ) : trialState.status === 'error' ? (
          <p role="status" className="mt-2 text-sm text-parchment-dim">
            {`Rejected cases are unavailable: ${trialState.error.message}`}
          </p>
        ) : trialState.data.prosecutor_cases.filter((item) => item.status === 'rejected').length === 0 ? (
          <p className="mt-2 text-sm text-parchment-dim">No rejected visible cases are reported.</p>
        ) : (
          <ul className="mt-2 space-y-2 text-sm">
            {trialState.data.prosecutor_cases.filter((item) => item.status === 'rejected').map((item) => (
              <li key={item.case_id} className="rounded border border-parchment-dim/20 p-3">
                <strong className="font-mono">{item.case_id}</strong>
                {item.intent && <span> · {item.intent}</span>}
                <p className="mt-1">{item.reject_reason ?? 'Rejection reason not reported.'}</p>
              </li>
            ))}
          </ul>
        )}
        <p className="mt-3 text-xs text-parchment-dim">Holdout inputs remain sealed; only aggregate counts may be shown.</p>
      </section>

      <section className="courtroom-panel p-4" aria-labelledby="patch-review-title">
        <h2 id="patch-review-title" className="courtroom-heading text-xl">Patch review findings</h2>
        <FindingList title="Forbidden edits" values={forbiddenEdits} />
        <FindingList
          title="Literal warnings"
          values={literalWarnings ?? []}
          unavailable={literalWarnings === undefined}
        />
      </section>

      <section className="courtroom-panel p-4" aria-labelledby="certificate-title">
        <h2 id="certificate-title" className="courtroom-heading text-xl">Certificate</h2>
        {hashes && Object.keys(hashes).length > 0 ? (
          <dl className="mt-3 space-y-2 text-sm">
            {Object.entries(hashes).sort(([a], [b]) => a.localeCompare(b)).map(([name, value]) => (
              <div key={name}>
                <dt className="text-xs text-parchment-dim">{name} hash</dt>
                <dd className="break-all font-mono">{value === null ? 'Not produced' : String(value)}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p className="mt-2 text-sm text-parchment-dim">Certificate hashes are not available.</p>
        )}
        {typeof repeatPolicy?.statement === 'string' && (
          <p className="mt-3 text-sm">{repeatPolicy.statement}</p>
        )}
        {typeof repeatPolicy?.shuffle_seed === 'string' && (
          <p className="mt-2 text-xs text-parchment-dim">Shuffle seed: {repeatPolicy.shuffle_seed}</p>
        )}
        <p className="mt-3 rounded border border-candle/50 p-3 text-sm">
          Production deployment: <strong>{report.production_deployment ?? 'not performed'}</strong>
        </p>
        {certificate ? (
          <a
            className="mt-3 inline-block text-sm text-candle underline underline-offset-4"
            href={`/api/v1/investigations/${encodeURIComponent(id)}/certificate.pdf`}
          >
            Open certificate.pdf
          </a>
        ) : (
          <p className="mt-3 text-sm text-parchment-dim">No certificate was issued for this investigation.</p>
        )}
      </section>

      <PullRequestPanel verdict={verdict} trial={trial} sourceKind={source.kind} />
      <JuryPanel investigationId={id} sourceKind={source.kind} checks={trial ? Object.keys(latestAttemptChecks(trial) ?? {}) : []} />
      <LedgerIntegrity investigationId={id} sourceKind={source.kind} />
      <MutationPanel investigationId={id} verdict={verdict} sourceKind={source.kind} />

      {report.limitations && report.limitations.length > 0 && (
        <section className="courtroom-panel p-4" aria-labelledby="limitations-title">
          <h2 id="limitations-title" className="courtroom-heading text-xl">Limitations</h2>
          <ul className="mt-2 list-disc space-y-1 pl-5 text-sm">
            {report.limitations.map((limitation) => <li key={limitation}>{limitation}</li>)}
          </ul>
        </section>
      )}

      <ProvenanceLegend />
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/counterfactual`}>
        Compare the three timelines
      </Link>
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/branches`}>
        Branching timelines: what if one thing were different?
      </Link>
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/reproduction`}>
        Reproduction trials: how often does it fail?
      </Link>
    </section>
  )
}

function FindingList({ title, values, unavailable = false }: { title: string; values: string[]; unavailable?: boolean }) {
  return (
    <div className="mt-3">
      <h3 className="text-sm font-semibold">{title}</h3>
      {unavailable ? (
        <p className="mt-1 text-sm text-parchment-dim">Not reported by the trial endpoint.</p>
      ) : values.length === 0 ? (
        <p className="mt-1 text-sm text-parchment-dim">None reported.</p>
      ) : (
        <ul className="mt-1 list-disc space-y-1 pl-5 text-sm">{values.map((value) => <li key={value}>{value}</li>)}</ul>
      )}
    </div>
  )
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? value as Record<string, unknown>
    : undefined
}

function stringArray(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : []
}

function latestLiteralWarnings(trial: Trial): string[] | undefined {
  const verdict = latestAttemptVerdict(trial)
  const warnings = verdict?.literal_warnings
  return Array.isArray(warnings) ? warnings.filter((item): item is string => typeof item === 'string') : undefined
}

function latestAttemptVerdict(trial: Trial): Record<string, unknown> | undefined {
  const attempt = [...trial.attempts].sort((a, b) => b.attempt_number - a.attempt_number)[0]
  return attempt ? asRecord(attempt.verdict) : undefined
}

function latestAttemptChecks(trial: Trial): Record<string, unknown> | undefined {
  return asRecord(latestAttemptVerdict(trial)?.checks)
}

function latestDefenseFeedback(trial: Trial): string[] {
  const feedback = stringArray(latestAttemptVerdict(trial)?.feedback_for_defense)
  return feedback.filter((message) => !/\bholdout\b/i.test(message))
}
