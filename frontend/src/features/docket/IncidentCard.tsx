import { useState } from 'react'
import { useNavigate } from 'react-router-dom'

import type { Incident } from '../../api/client'
import { ApiRequestError } from '../../api/source'
import { useDataSource } from '../../api/dataSourceCtx'
import { FidelityBadge, StatusBadge } from '../../components/Badges'
import { formatUtc, plural, shortSha } from '../../lib/format'

/** One case on the docket (§28.6): error, route, commit, count, fidelity. */
export function IncidentCard({ incident }: { incident: Incident }) {
  const titleId = `incident-${incident.id}-title`
  const source = useDataSource()
  const navigate = useNavigate()
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function putOnTrial() {
    setBusy(true)
    setError(null)
    try {
      const id = await source.startInvestigation(incident.id)
      navigate(`/investigations/${id}/feasibility`)
    } catch (e) {
      setError(incidentActionError(e))
      setBusy(false)
    }
  }
  return (
    <article
      aria-labelledby={titleId}
      className="rounded-lg border border-parchment-dim/25 bg-panel p-5 shadow-[inset_0_0_0_1px_rgba(239,227,200,0.04)]"
    >
      <header className="flex flex-wrap items-center gap-3">
        <StatusBadge value={incident.status} />
        <FidelityBadge value={incident.fidelity_hint} />
        <span className="ml-auto text-xs text-parchment-dim">{incident.environment}</span>
      </header>

      <h2 id={titleId} className="mt-3 font-mono text-base text-parchment">
        {incident.error_type}
      </h2>
      <p className="mt-1 font-mono text-sm text-parchment-dim">
        {incident.service} · {incident.route_template ?? 'unknown route'}
      </p>

      <dl className="mt-4 grid grid-cols-2 gap-x-6 gap-y-2 text-sm sm:grid-cols-4">
        <div>
          <dt className="text-xs uppercase tracking-wide text-parchment-dim">Commit</dt>
          <dd className="font-mono" title={incident.commit_sha ?? undefined}>
            {shortSha(incident.commit_sha)}
          </dd>
        </div>
        <div className="min-w-0">
          <dt className="text-xs uppercase tracking-wide text-parchment-dim">Deployment</dt>
          <dd className="break-all font-mono" title={incident.last_seen_deployment_id ?? undefined}>
            {incident.last_seen_deployment_id ?? '—'}
          </dd>
        </div>
        <div>
          <dt className="text-xs uppercase tracking-wide text-parchment-dim">Occurrences</dt>
          <dd>{plural(incident.occurrence_count, 'time')}</dd>
        </div>
        <div>
          <dt className="text-xs uppercase tracking-wide text-parchment-dim">First seen</dt>
          <dd>
            <time dateTime={incident.first_seen}>{formatUtc(incident.first_seen)}</time>
          </dd>
        </div>
      </dl>

      <div className="mt-4 flex items-center gap-3">
        <button
          type="button"
          onClick={putOnTrial}
          disabled={busy}
          className="rounded border border-candle px-3 py-1 text-sm text-candle hover:bg-candle/10 disabled:opacity-50"
        >
          ⚖ Put on trial
        </button>
        {error && (
          <span role="alert" className="text-xs text-seal">
            {error}
          </span>
        )}
      </div>

      {(incident.reopen_count ?? 0) > 0 && (
        <p className="mt-3 text-xs text-seal">↺ Reopened {plural(incident.reopen_count ?? 0, 'time')} after resolution</p>
      )}
    </article>
  )
}

function incidentActionError(error: unknown): string {
  if (error instanceof ApiRequestError && error.status === 429) {
    return error.retryAfter
      ? `Rate limit reached. Retry-After: ${error.retryAfter}.`
      : 'Rate limit reached. Please try again shortly.'
  }
  if (error instanceof ApiRequestError && error.status === 503) {
    return 'The investigation service is unavailable because the kill switch is active. Try again later.'
  }
  return error instanceof Error ? error.message : String(error)
}
