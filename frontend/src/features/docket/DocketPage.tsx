import { useState } from 'react'

import type { Incident } from '../../api/client'
import { useDataSource } from '../../api/dataSourceCtx'
import { useAsync } from '../../api/useAsync'
import { Empty, ErrorState, Loading } from '../../components/States'
import { IncidentCard } from './IncidentCard'

type Filter = 'active' | 'all'

const ACTIVE: ReadonlySet<Incident['status']> = new Set(['OPEN', 'REOPENED', 'ACKNOWLEDGED', 'INVESTIGATING'])

/** The docket (U02, §28.6): incidents awaiting trial, most recently seen first. */
export function DocketPage() {
  const source = useDataSource()
  const [reloadCount, setReloadCount] = useState(0)
  const [resetMessage, setResetMessage] = useState<string | null>(null)
  const [resetBusy, setResetBusy] = useState(false)
  const state = useAsync(() => source.listIncidents(), [source, reloadCount])
  const demoStatus = useAsync(() => source.getDemoStatus(), [source, reloadCount])
  const [filter, setFilter] = useState<Filter>('active')

  const visible =
    state.status === 'ready' ? state.data.filter((i) => filter === 'all' || ACTIVE.has(i.status)) : []

  async function resetDemo() {
    setResetBusy(true)
    setResetMessage(null)
    try {
      const result = await source.resetDemoSession()
      if (result.status === 501) setResetMessage('Demo reset is not available yet; the backend endpoint is still being built.')
      else if (result.status === 204) setResetMessage('Demo session reset. A new session is ready.')
      else if (result.code === 'ACTIVE_INVESTIGATION') setResetMessage('Finish or cancel your active investigation before resetting the demo session.')
      else if (result.code === 'UNKNOWN_SESSION') setResetMessage('Your demo session was not found. Reload the page to get a new session.')
      else setResetMessage(`Demo reset could not be completed (HTTP ${result.status}).`)
    } catch (error) {
      setResetMessage(error instanceof Error ? `Demo reset failed: ${error.message}` : 'Demo reset failed.')
    } finally {
      setResetBusy(false)
      setReloadCount((count) => count + 1)
    }
  }

  return (
    <section aria-labelledby="docket-title">
      <div className="flex flex-wrap items-end gap-4">
        <div>
          <h1 id="docket-title" className="font-display text-4xl">
            The Docket
          </h1>
          <p className="mt-1 text-sm text-parchment-dim">
            Cases awaiting trial. Grouping shows similarity, not identity: each trial pins one occurrence.
          </p>
        </div>
        <fieldset className="ml-auto flex gap-1 rounded border border-panel p-1" aria-label="Filter incidents">
          {(['active', 'all'] as const).map((f) => (
            <label
              key={f}
              className={`cursor-pointer rounded px-3 py-1 text-sm ${filter === f ? 'bg-panel text-candle' : 'text-parchment-dim'}`}
            >
              <input
                type="radio"
                name="docket-filter"
                value={f}
                checked={filter === f}
                onChange={() => setFilter(f)}
                className="sr-only"
              />
              {f === 'active' ? 'Active' : 'All'}
            </label>
          ))}
        </fieldset>
      </div>

      <section className="mt-4 rounded border border-candle/40 bg-panel p-4" aria-label="Guest demo status">
        <p className="text-sm">
          {demoStatus.status === 'ready' ? (
            <>
              {source.kind === 'fixtures' && <strong>FIXTURE PREVIEW: </strong>}
              {demoStatus.data.guest
                ? `Guest demo, ${demoStatus.data.mode.toUpperCase()} mode, answers are ${demoStatus.data.mode === 'replay' ? 'recorded' : 'live'}`
                : `Demo mode: ${demoStatus.data.mode.toUpperCase()}, guest access is off`}
              <span className="text-parchment-dim">
                {' '}{demoStatus.data.guest && typeof demoStatus.data.runs_left_this_hour === 'number'
                  ? `${demoStatus.data.runs_left_this_hour} of ${demoStatus.data.runs_per_hour} runs left this hour; `
                  : `${demoStatus.data.runs_per_hour} runs per hour; `}
                Active runs: {demoStatus.data.active_runs} of {demoStatus.data.max_active_runs}; kill switch: {demoStatus.data.kill_switch ? 'on' : 'off'}.
              </span>
            </>
          ) : demoStatus.status === 'error' ? (
            'Guest/demo status is not available yet; the API has not reported its mode or guest status.'
          ) : (
            'Loading guest demo status.'
          )}
        </p>
        <div className="mt-2 flex flex-wrap items-center gap-3">
          <button
            type="button"
            onClick={resetDemo}
            disabled={resetBusy}
            className="rounded border border-candle px-3 py-1 text-sm text-candle hover:bg-candle/10 disabled:opacity-50"
          >
            Reset demo
          </button>
          {resetMessage && <p role="status" className="text-sm">{resetMessage}</p>}
        </div>
      </section>

      <div className="mt-6">
        {state.status === 'loading' && <Loading what="incidents" />}
        {state.status === 'error' && <ErrorState error={state.error} />}
        {state.status === 'ready' && visible.length === 0 && (
          <Empty>{filter === 'active' ? 'No active incidents. The court is quiet.' : 'No incidents yet.'}</Empty>
        )}
        {visible.length > 0 && (
          <ul className="grid gap-4 lg:grid-cols-2" aria-label="Incidents">
            {visible.map((inc) => (
              <li key={inc.id}>
                <IncidentCard incident={inc} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}
