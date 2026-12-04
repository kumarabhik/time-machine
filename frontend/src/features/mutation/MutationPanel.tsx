import { useCallback, useEffect, useState } from 'react'

import type { SourceKind } from '../../api/source'
import { mutationApiLive, type MutationApi, type MutationMutant, type MutationRun } from './mutationApi'

type Props = {
  investigationId: string
  /** The investigation's candidate verdict; the panel is offered only for PROVEN. */
  verdict: string | undefined
  sourceKind: SourceKind
  api?: MutationApi
  pollMs?: number
}

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; runs: MutationRun[] }

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** Every outcome has an icon and a word, never color alone. */
const ICON: Record<MutationMutant['outcome'], string> = { KILLED: '✔', SURVIVED: '?', BUILD_ERROR: '!', INCONCLUSIVE: '!', NOT_RUN: '–' }

const pct = (v: number) => `${Math.round(v * 100)}%`

/** Mutation testing of the Prosecutor's tests (P2-09, A28.4): a report about the tests, never the verdict. */
export function MutationPanel({ investigationId, verdict, sourceKind, api = mutationApiLive, pollMs = 5000 }: Props) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [saving, setSaving] = useState(false)
  const [startError, setStartError] = useState<string>()
  const active = sourceKind === 'live' && verdict === 'PROVEN'

  const refresh = useCallback(async () => {
    try {
      setLoad({ kind: 'ready', runs: await api.list(investigationId) })
    } catch (err) {
      setLoad({ kind: 'error', message: message(err) })
    }
  }, [api, investigationId])

  useEffect(() => {
    if (!active) return
    let stop = false
    api.list(investigationId).then(
      (runs) => !stop && setLoad({ kind: 'ready', runs }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: message(err) }),
    )
    return () => {
      stop = true
    }
  }, [active, api, investigationId])

  const latest = load.kind === 'ready' ? load.runs[load.runs.length - 1] : undefined
  const running = latest?.status === 'RUNNING'
  useEffect(() => {
    if (!active || !running) return
    const timer = setInterval(() => void refresh(), pollMs)
    return () => clearInterval(timer)
  }, [active, running, pollMs, refresh])

  async function start() {
    setSaving(true)
    setStartError(undefined)
    try {
      await api.start(investigationId)
      await refresh()
    } catch (err) {
      const text = message(err)
      setStartError(text.includes('403') ? `${text}. Starting a run needs start_investigation.` : text)
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="courtroom-panel p-4" aria-labelledby="mutation-title">
      <h2 id="mutation-title" className="courtroom-heading text-xl">Test strength</h2>
      <p className="mt-2 text-sm">
        Small faults (mutants) are made in the proven patch's source and the visible cases are run against each. A mutant
        that no case fails is a lead about the tests. This is a report about the tests: it never changes the verdict, and
        the sealed holdouts are not run.
      </p>
      {sourceKind !== 'live' ? (
        <p className="mt-3 text-sm text-parchment-dim">Mutation testing needs the live API; fixture data has no sandbox to run mutants in.</p>
      ) : verdict !== 'PROVEN' ? (
        <p className="mt-3 text-sm text-parchment-dim">Mutation testing is offered only for a PROVEN patch.</p>
      ) : load.kind === 'loading' ? (
        <p className="mt-3 text-sm">Loading the mutation runs…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="mt-3 text-sm">The mutation runs could not be read: {load.message}</p>
      ) : (
        <div className="mt-3 space-y-3 text-sm">
          {latest && <RunView run={latest} />}
          {!running && (
            <button type="button" className="rounded border border-candle px-3 py-1 focus-visible:outline focus-visible:outline-2" onClick={start} disabled={saving}>
              {saving ? 'Starting…' : 'Measure test strength'}
            </button>
          )}
          {startError && <p role="alert">{startError}</p>}
        </div>
      )}
    </section>
  )
}

function RunView({ run }: { run: MutationRun }) {
  if (run.status === 'RUNNING') {
    return (
      <p>
        <span aria-hidden="true" className="mr-2">…</span>
        <strong>RUNNING</strong>
        {' '}
        up to {run.max_mutants} mutants, about 90 seconds per mutant, one after the other.
      </p>
    )
  }
  if (run.status === 'FAILED') {
    return (
      <div>
        <p><span aria-hidden="true" className="mr-2">✖</span><strong>FAILED</strong></p>
        <p role="alert">The run ended without a result: {run.error ?? 'no details'}</p>
      </div>
    )
  }
  const s = run.summary
  return (
    <div className="space-y-2">
      <p><span aria-hidden="true" className="mr-2">✔</span><strong>COMPLETED</strong></p>
      {run.baseline === 'FAILED' && <p role="alert">{run.baseline_detail ?? 'The proven patch itself failed a visible case, so no mutant result is reported.'}</p>}
      {s && <p>{s.statement}</p>}
      {s?.rate && (
        <p>
          {`${s.rate.killed} of ${s.rate.evaluated} killed (95% interval ${pct(s.rate.lower)} to ${pct(s.rate.upper)})`}
          {s.rate_without_prosecutor && `; without the Prosecutor's cases ${s.rate_without_prosecutor.killed} of ${s.rate_without_prosecutor.evaluated}`}
        </p>
      )}
      {run.mutants && run.mutants.length > 0 && (
        <table aria-label="Mutants" className="w-full text-left">
          <thead>
            <tr><th scope="col">Mutant</th><th scope="col">Where</th><th scope="col">Change</th><th scope="col">Outcome</th><th scope="col">Failed by</th></tr>
          </thead>
          <tbody>
            {run.mutants.map((m) => (
              <tr key={m.id}>
                <th scope="row">{m.id}</th>
                <td><code>{m.path}:{m.line}</code></td>
                <td><code>{m.original}</code> → <code>{m.replacement}</code></td>
                <td>
                  <span aria-hidden="true" className="mr-1">{ICON[m.outcome]}</span>
                  <strong>{m.outcome}</strong>
                  {m.detail && <span className="block text-parchment-dim">{m.detail}</span>}
                </td>
                <td>{m.killed_by.length > 0 ? m.killed_by.join(', ') : 'no case'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {s && (
        <ul className="list-disc space-y-1 pl-5 text-parchment-dim">
          {s.assumptions.map((a) => <li key={a}>{a}</li>)}
        </ul>
      )}
    </div>
  )
}
