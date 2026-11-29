import type { ResultsBundle } from '../../api/source'

type ResultRun = ResultsBundle['runs'][number]
type CaseExecution = NonNullable<ResultRun['executions']>[number]

export function NonHoldoutExecutions({ executions }: { executions: CaseExecution[] }) {
  const visible = executions.filter((execution) => execution.suite !== 'holdout')
  if (visible.length === 0) return null
  return (
    <div className="mt-3 border-t border-parchment-dim/20 pt-3">
      <h3 className="text-xs font-semibold">Case observations</h3>
      <ul className="mt-2 space-y-1">
        {visible.map((execution) => (
          <li key={`${execution.case_id}-${execution.repeat_no}`} className="flex flex-wrap gap-2">
            <span data-state-badge>{execution.state}</span>
            <span className="font-mono">{execution.case_id}</span>
            <span>repeat {execution.repeat_no}</span>
            <span className="text-parchment-dim">{execution.outcome_class}</span>
            {execution.failures?.map((failure, index) => (
              <span className="text-seal" key={`${failure}-${index}`}>{failure}</span>
            ))}
          </li>
        ))}
      </ul>
    </div>
  )
}

export function HoldoutSummary({ runs }: { runs: ResultRun[] }) {
  const executions = runs.flatMap((run) => run.executions ?? [])
    .filter((execution) => execution.suite === 'holdout')
  if (executions.length === 0) return null
  const count = (state: CaseExecution['state']) => executions.filter((execution) => execution.state === state).length
  return (
    <p className="courtroom-panel p-4 text-sm" role="status" aria-label="Holdout aggregate counts">
      Holdout observations: {executions.length} total; {count('PASS')} pass; {count('FAIL')} fail
      {count('MISSING') > 0 && `; ${count('MISSING')} missing`}
      {count('ERROR') > 0 && `; ${count('ERROR')} errors`}
    </p>
  )
}

export function RunEvidence({ run }: { run: ResultRun }) {
  const host = run.resource_usage?.host
  const hostMetrics = host ? [
    ['CPU seconds', host.cpu_seconds],
    ['Peak memory bytes', host.memory_peak_bytes],
    ['Peak processes', host.pids_peak],
    ['OOM killed', host.oom_killed],
    ['Exit code', host.exit_code],
    ['Log bytes', host.log_bytes],
  ] as const : []
  const wardenMetrics = run.resource_usage?.warden_display_only

  return (
    <div className="mt-3 space-y-3 border-t border-parchment-dim/20 pt-3 text-xs">
      <dl className="grid gap-x-3 gap-y-2 sm:grid-cols-2">
        <EvidenceField label="Run ID" value={run.id} />
        <EvidenceField label="Patch ID" value={run.patch_id} />
        <EvidenceField label="Image digest" value={run.actual_image_digest} />
        <EvidenceField label="Fixture digest" value={run.fixture_digest} />
        <EvidenceField label="Duration" value={run.duration_ms === undefined || run.duration_ms === null ? undefined : `${run.duration_ms.toLocaleString()} ms`} />
      </dl>

      <section aria-label="Step observations">
        <h3 className="font-semibold">Step observations</h3>
        {run.steps && run.steps.length > 0 ? (
          <ul className="mt-1 space-y-1">
            {run.steps.map((step, index) => (
              <li key={`${step.id ?? 'step'}-${index}`}>
                {step.id ?? `Step ${index + 1}`}: HTTP {step.status}; {step.transport}
              </li>
            ))}
          </ul>
        ) : <p>Not reported.</p>}
      </section>

      <section aria-label="Database row changes">
        <h3 className="font-semibold">Database row changes</h3>
        {Array.isArray(run.db_changes) ? run.db_changes.length > 0 ? (
          <ul className="mt-1 space-y-1">
            {run.db_changes.map((change, index) => (
              <li key={`${change.table}-${change.key}-${index}`}>
                {change.table} / {change.kind} / {change.key}
                {change.columns?.map((column) => (
                  <span key={column.column}>; {column.column}: {jsonValue(column.before)} to {jsonValue(column.after)}</span>
                ))}
              </li>
            ))}
          </ul>
        ) : <p>No row changes reported.</p> : <p>Not reported or withheld by the API.</p>}
      </section>

      <section aria-label="Mock recorder calls">
        <h3 className="font-semibold">Mock recorder calls</h3>
        {run.mock_calls ? (
          <>
            <p>Recorder integrity: {run.mock_calls.ok ? 'OK' : 'FAILED'}</p>
            {Object.keys(run.mock_calls.counts).length > 0 ? (
              <ul className="mt-1 space-y-1">
                {Object.entries(run.mock_calls.counts).sort(([left], [right]) => left.localeCompare(right)).map(([name, count]) => (
                  <li key={name}>{name}: {count}</li>
                ))}
              </ul>
            ) : <p>No dependency calls recorded.</p>}
          </>
        ) : <p>Not reported.</p>}
      </section>

      <section aria-label="Host resource usage">
        <h3 className="font-semibold">Host resource usage (trusted)</h3>
        {hostMetrics.length > 0 ? (
          <ul className="mt-1 space-y-1">
            {hostMetrics.filter((item) => item[1] !== undefined).map(([label, value]) => (
              <li key={label}>{label}: {typeof value === 'boolean' ? value ? 'yes' : 'no' : value}</li>
            ))}
            {host?.cpu_seconds !== undefined && <li>{host.cpu_seconds} seconds</li>}
            {host?.memory_peak_bytes !== undefined && <li>{host.memory_peak_bytes} bytes</li>}
            {host?.pids_peak !== undefined && <li>{host.pids_peak} processes</li>}
          </ul>
        ) : <p>Not reported.</p>}
      </section>
      {wardenMetrics && (
        <section aria-label="Warden display-only resource usage">
          <h3 className="font-semibold">Warden resource usage (display only)</h3>
          <pre className="mt-1 whitespace-pre-wrap">{JSON.stringify(wardenMetrics, null, 2)}</pre>
        </section>
      )}
    </div>
  )
}

function EvidenceField({ label, value }: { label: string; value: string | number | null | undefined }) {
  return (
    <div>
      <dt className="text-parchment-dim">{label}</dt>
      <dd className="break-all font-mono">{value ?? 'Not reported'}</dd>
    </div>
  )
}

function jsonValue(value: unknown): string {
  if (value === undefined) return 'not reported'
  const json = JSON.stringify(value)
  return json ?? 'not reported'
}
