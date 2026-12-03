import { useEffect, useState } from 'react'

import { PROJECT_ID } from '../../api/client'
import { useDataSource } from '../../api/dataSourceCtx'
import type { SourceKind } from '../../api/source'
import { liveExplorerApi, type DependencyGraph, type ExplorerApi, type Trace, type TraceList } from './explorerApi'

type Load<T> = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; data: T }

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/**
 * Hook: one request per key; errors are kept, not thrown. Each result remembers the key it was
 * loaded for, so a result for an older key reads as loading (no setState inside the effect body).
 */
function useLoad<T>(enabled: boolean, load: () => Promise<T>, key: string): Load<T> {
  const [state, setState] = useState<{ key: string; load: Load<T> }>()
  useEffect(() => {
    if (!enabled) return
    let stop = false
    load().then(
      (data) => !stop && setState({ key, load: { kind: 'ready', data } }),
      (err: unknown) => !stop && setState({ key, load: { kind: 'error', message: message(err) } }),
    )
    return () => {
      stop = true
    }
    // load changes identity every render; key says when to reload.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, key])
  return state?.key === key ? state.load : { kind: 'loading' }
}

/** The explorer (P2-12, P2-16) for the current data source. */
export function ExplorerPage({ api }: { api?: ExplorerApi }) {
  const source = useDataSource()
  return <ExplorerView sourceKind={source.kind} projectId={PROJECT_ID} api={api} />
}

type Props = { sourceKind: SourceKind; projectId: string; api?: ExplorerApi }

/** The dependency graph and trace correlation, read-only, from stored data. */
export function ExplorerView({ sourceKind, projectId, api = liveExplorerApi }: Props) {
  const live = sourceKind === 'live'
  const graph = useLoad(live, () => api.graph(projectId), `graph:${projectId}`)
  const traces = useLoad(live, () => api.traces(projectId), `traces:${projectId}`)
  const [selected, setSelected] = useState<string>()
  const trace = useLoad(live && selected !== undefined, () => api.trace(projectId, selected ?? ''), `trace:${projectId}:${selected ?? ''}`)

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="explorer-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Explorer · FR17, §6.1</p>
        <h1 id="explorer-title" className="courtroom-heading text-4xl">Dependencies and traces</h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          What the project's services depend on, with the outbound calls the trusted mock recorder counted in sandbox runs,
          and the stored events that share a trace ID across services. Nothing is inferred: a link that is not stored is not
          drawn.
        </p>
      </header>
      {!live ? (
        <p className="text-sm text-parchment-dim">The explorer needs the live API; fixture data has no stored runs or traces.</p>
      ) : (
        <>
          <GraphSection load={graph} />
          <TracesSection load={traces} selected={selected} onSelect={setSelected} trace={selected ? trace : undefined} />
        </>
      )}
    </section>
  )
}

function GraphSection({ load }: { load: Load<DependencyGraph> }) {
  if (load.kind === 'loading') return <p className="text-sm">Loading the dependency graph…</p>
  if (load.kind === 'error') return <p role="alert" className="text-sm">The dependency graph could not be read: {load.message}</p>
  const g = load.data
  return (
    <section className="space-y-3 text-sm" aria-labelledby="graph-title">
      <h2 id="graph-title" className="courtroom-heading text-2xl">Dependency graph</h2>
      <p>Calls counted in {g.observed_runs} sandbox runs.</p>
      {g.services.map((s) => (
        <div key={s.service} className="courtroom-panel space-y-2 p-4">
          <h3 className="font-mono text-base">{s.service}</h3>
          <p className="text-xs text-parchment-dim">Routes: {s.routes.length > 0 ? s.routes.join(', ') : 'none registered'}</p>
          {s.dependencies.length > 0 && (
            <table className="w-full text-left text-xs" aria-label={`Dependencies of ${s.service}`}>
              <thead>
                <tr>
                  <th className="p-1">Operation</th>
                  <th className="p-1">Declared endpoint</th>
                  <th className="p-1">Observed calls</th>
                </tr>
              </thead>
              <tbody>
                {s.dependencies.flatMap((d) =>
                  d.operations.map((o) => (
                    <tr key={`${d.name}.${o.operation}`}>
                      <td className="p-1 font-mono">{d.name}.{o.operation}</td>
                      <td className="p-1 font-mono">{o.declared ? o.endpoint : <strong>UNDECLARED</strong>}</td>
                      <td className="p-1 font-mono">{o.observed_calls}</td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
          )}
        </div>
      ))}
      <Notes notes={g.notes} />
    </section>
  )
}

type TracesProps = { load: Load<TraceList>; selected?: string; onSelect: (id: string) => void; trace?: Load<Trace> }

function TracesSection({ load, selected, onSelect, trace }: TracesProps) {
  if (load.kind === 'loading') return <p className="text-sm">Loading traces…</p>
  if (load.kind === 'error') return <p role="alert" className="text-sm">The traces could not be read: {load.message}</p>
  const l = load.data
  return (
    <section className="space-y-3 text-sm" aria-labelledby="traces-title">
      <h2 id="traces-title" className="courtroom-heading text-2xl">Traces</h2>
      {l.items.length === 0 ? (
        <p className="text-parchment-dim">No stored event carries a trace ID yet.</p>
      ) : (
        <ul className="space-y-1">
          {l.items.map((t) => (
            <li key={t.trace_id}>
              <button
                type="button"
                className={`rounded border px-2 py-1 text-left font-mono text-xs ${selected === t.trace_id ? 'border-candle text-candle' : 'border-parchment-dim/40'}`}
                onClick={() => onSelect(t.trace_id)}
              >
                {t.trace_id.slice(0, 12)}… · {t.events} events, {t.failures} failed · {t.services.join(' → ')}
                {t.incident_ids.length > 0 && ` · ${t.incident_ids.join(', ')}`}
              </button>
            </li>
          ))}
        </ul>
      )}
      {trace && <TraceEvents load={trace} />}
      <Notes notes={l.notes} />
    </section>
  )
}

function TraceEvents({ load }: { load: Load<Trace> }) {
  if (load.kind === 'loading') return <p>Loading the trace…</p>
  if (load.kind === 'error') return <p role="alert">The trace could not be read: {load.message}</p>
  const t = load.data
  return (
    <table className="courtroom-panel w-full text-left text-xs" aria-label={`Events of trace ${t.trace_id}`}>
      <thead>
        <tr>
          <th className="p-1">Time</th>
          <th className="p-1">Service</th>
          <th className="p-1">Event</th>
          <th className="p-1">Incidents</th>
        </tr>
      </thead>
      <tbody>
        {t.events.map((e) => (
          <tr key={e.event_id}>
            <td className="p-1 font-mono">
              {e.occurred_at}
              {e.clock_skew && ' (clock skew)'}
            </td>
            <td className="p-1 font-mono">{e.service}</td>
            <td className="p-1">
              {e.event_type}
              {e.route_template && ` ${e.route_template}`}
              {e.error_type && ` · ${e.error_type}`}
            </td>
            <td className="p-1 font-mono">{e.incident_ids.join(', ') || '—'}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function Notes({ notes }: { notes: string[] }) {
  return (
    <ul className="list-disc space-y-1 pl-5 text-xs text-parchment-dim">
      {notes.map((n) => (
        <li key={n}>{n}</li>
      ))}
    </ul>
  )
}
