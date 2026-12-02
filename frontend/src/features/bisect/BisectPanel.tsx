import { useEffect, useState } from 'react'

import type { SourceKind } from '../../api/source'
import { bisectApiLive, shaPattern, type Bisect, type BisectApi } from './bisectApi'

type Props = {
  investigationId: string
  sourceKind: SourceKind
  api?: BisectApi
  /** How often a RUNNING bisect is read again. */
  pollMs?: number
}

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; bisect: Bisect | null }

const short = (sha: string) => sha.slice(0, 12)
const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** Git bisect (P2-03, §24.1): find the first commit where the incident fails, by replay. */
export function BisectPanel({ investigationId, sourceKind, api = bisectApiLive, pollMs = 3000 }: Props) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [startError, setStartError] = useState<string>()
  const [starting, setStarting] = useState(false)
  const [good, setGood] = useState('')
  const [repeats, setRepeats] = useState(2)
  const live = sourceKind === 'live'
  const running = load.kind === 'ready' && load.bisect?.status === 'RUNNING'

  useEffect(() => {
    if (!live) return
    let stop = false
    api.get(investigationId).then(
      (bisect) => !stop && setLoad({ kind: 'ready', bisect }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: message(err) }),
    )
    return () => {
      stop = true
    }
  }, [api, investigationId, live])

  useEffect(() => {
    if (!running) return
    const timer = setInterval(() => {
      api.get(investigationId).then(
        (bisect) => setLoad({ kind: 'ready', bisect }),
        (err: unknown) => setLoad({ kind: 'error', message: message(err) }),
      )
    }, pollMs)
    return () => clearInterval(timer)
  }, [api, investigationId, pollMs, running])

  const goodValid = good === '' || shaPattern.test(good)

  async function start() {
    setStarting(true)
    setStartError(undefined)
    try {
      const bisect = await api.start(investigationId, good ? { good_commit: good, repeats } : { repeats })
      setLoad({ kind: 'ready', bisect })
    } catch (err) {
      setStartError(message(err))
    } finally {
      setStarting(false)
    }
  }

  return (
    <section className="courtroom-panel p-4" aria-labelledby="bisect-title">
      <h2 id="bisect-title" className="courtroom-heading text-xl">Git bisect</h2>
      <p className="mt-2 text-sm">
        Replays this incident's pinned scenario on the commits between a passing commit and the failing one, by binary
        search, to find the first commit where it fails. Only the code changes between runs; a commit that cannot be judged
        is skipped and named, never guessed.
      </p>
      {!live ? (
        <p className="mt-3 text-sm text-parchment-dim">Bisect needs the live API; fixture data has no history to replay.</p>
      ) : load.kind === 'loading' ? (
        <p className="mt-3 text-sm">Loading the bisect…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="mt-3 text-sm">The bisect could not be read: {load.message}</p>
      ) : load.bisect ? (
        <BisectView bisect={load.bisect} />
      ) : (
        <form
          className="mt-3 space-y-2 text-sm"
          onSubmit={(e) => {
            e.preventDefault()
            void start()
          }}
        >
          <label className="block">
            Good commit (optional, full SHA; empty uses the previous commit when J07 saw it pass)
            <input
              className="mt-1 block w-full rounded border border-parchment-dim/40 bg-night px-2 py-1 font-mono"
              value={good}
              onChange={(e) => setGood(e.target.value.trim())}
              aria-invalid={!goodValid}
            />
          </label>
          {!goodValid && <p className="text-xs">A commit is 40 lowercase hex characters.</p>}
          <label className="block">
            Repeats per commit
            <select className="ml-2 rounded border border-parchment-dim/40 bg-night px-2 py-1" value={repeats} onChange={(e) => setRepeats(Number(e.target.value))}>
              {[1, 2, 3].map((n) => (
                <option key={n} value={n}>{n}</option>
              ))}
            </select>
          </label>
          <button type="submit" className="rounded border border-candle px-3 py-1 text-candle disabled:opacity-50" disabled={!goodValid || starting}>
            {starting ? 'Starting…' : 'Start bisect'}
          </button>
          {startError && <p role="alert">The bisect did not start: {startError}</p>}
        </form>
      )}
    </section>
  )
}

function BisectView({ bisect }: { bisect: Bisect }) {
  return (
    <div className="mt-3 space-y-3 text-sm">
      <div role="status" className="rounded border border-parchment-dim/40 p-3">
        <p>
          <strong>{bisect.status}</strong> · {bisect.range_size} first-parent commits from {short(bisect.good_commit)} to{' '}
          {short(bisect.bad_commit)} · {bisect.repeats} {bisect.repeats === 1 ? 'replay' : 'replays'} per commit
        </p>
        {bisect.status === 'FOUND' && bisect.first_bad_commit && bisect.last_good_commit && (
          <>
            <p className="mt-1">First failing commit: <code>{short(bisect.first_bad_commit)}</code></p>
            <p>Last passing commit: <code>{short(bisect.last_good_commit)}</code></p>
          </>
        )}
        {bisect.status === 'INCONCLUSIVE' && bisect.candidates.length > 0 && (
          <p className="mt-1">
            The first failing commit is one of: {bisect.candidates.map((c) => <code key={c} className="mr-2">{short(c)}</code>)}
          </p>
        )}
        {bisect.reason && <p className="mt-1">{bisect.reason}</p>}
        {bisect.evidence_hash && <p className="mt-1 break-all font-mono text-xs">{bisect.evidence_hash}</p>}
      </div>
      {bisect.steps.length > 0 && (
        <table className="w-full text-left text-xs">
          <thead>
            <tr>
              <th>Step</th>
              <th>Commit</th>
              <th>Outcome</th>
              <th>Runs</th>
              <th>Why</th>
            </tr>
          </thead>
          <tbody>
            {bisect.steps.map((s) => (
              <tr key={s.step}>
                <td>{s.step}</td>
                <td className="font-mono">{short(s.commit_sha)}</td>
                <td>{s.outcome}</td>
                <td>{s.runs.map((r) => r.outcome_class).join(', ') || 'not run'}</td>
                <td>{s.reason}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <details>
        <summary className="cursor-pointer">Assumptions</summary>
        <ul className="mt-2 list-disc pl-5">
          {bisect.assumptions.map((a) => <li key={a}>{a}</li>)}
        </ul>
      </details>
    </div>
  )
}
