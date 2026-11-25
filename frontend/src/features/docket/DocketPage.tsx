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
  const state = useAsync(() => source.listIncidents(), [source])
  const [filter, setFilter] = useState<Filter>('active')

  const visible =
    state.status === 'ready' ? state.data.filter((i) => filter === 'all' || ACTIVE.has(i.status)) : []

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
