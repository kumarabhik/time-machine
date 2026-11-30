import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'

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
  const [existingId, setExistingId] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function putOnTrial() {
    setBusy(true)
    setError(null)
    setExistingId(null)
    try {
      const id = await source.startInvestigation(incident.id)
      navigate(`/investigations/${id}/feasibility`)
    } catch (e) {
      const detail = incidentActionError(e)
      setError(detail.message)
      setExistingId(detail.existingId ?? null)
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
            {error}{existingId && <> <Link className="underline" to={`/investigations/${existingId}/courtroom`}>Watch the running case</Link></>}
          </span>
        )}
      </div>

      {(incident.reopen_count ?? 0) > 0 && (
        <p className="mt-3 text-xs text-seal">↺ Reopened {plural(incident.reopen_count ?? 0, 'time')} after resolution</p>
      )}
    </article>
  )
}

function incidentActionError(error: unknown): { message: string; existingId?: string } {
  if (error instanceof ApiRequestError) {
    const wait = error.retryAfter && Number.isFinite(Number(error.retryAfter))
      ? ` Wait ${error.retryAfter} seconds before trying again.`
      : ' Please try again shortly.'
    switch (error.code) {
      case 'RUNS_PER_HOUR_LIMIT': return { message: `Your session reached its hourly run limit.${wait}` }
      case 'GLOBAL_RUNS_PER_HOUR_LIMIT': return { message: `The demo reached its global hourly run limit.${wait}` }
      case 'ACTIVE_RUNS_LIMIT': return { message: `The demo is running its maximum number of cases.${wait}` }
      case 'DEMO_PAUSED': return { message: 'The demo is paused. Try again later.' }
      case 'GUEST_REPLAY_ONLY': return { message: 'Guest sessions can only run recorded replays.' }
      case 'UNKNOWN_SESSION': return { message: 'Your demo session was not found. Reload the page to get a new session.' }
      case 'ACTIVE_INVESTIGATION_EXISTS':
        return { message: 'Another visitor is running this case.', ...(error.existingInvestigationId ? { existingId: error.existingInvestigationId } : {}) }
    }
    if (error.status === 429) return { message: error.retryAfter ? `Rate limit reached. Retry-After: ${error.retryAfter}.` : 'Rate limit reached. Please try again shortly.' }
    if (error.status === 503) return { message: 'The investigation service is unavailable because the kill switch is active. Try again later.' }
    if (error.status === 403) return { message: 'This session is not allowed to start the investigation.' }
    if (error.status === 409) return { message: 'Another investigation is already running for this case.' }
  }
  return { message: 'The investigation could not be started. Check the connection and try again.' }
}
