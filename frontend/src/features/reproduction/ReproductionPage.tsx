import { useEffect, useState, type FormEvent } from 'react'
import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import { ErrorState, Loading } from '../../components/States'
import {
  classificationCopy,
  liveReproductionApi,
  MAX_RUNS,
  MAX_TRIALS,
  MIN_RUNS,
  rateText,
  runCopy,
  type ReproductionApi,
  type ReproductionTrial,
} from './reproductionApi'
import '../courtroom/courtroom.css'

const POLL_MS = 3000

type Loaded = { items: ReproductionTrial[] } | { error: Error }

/** Flaky-failure repeated trials (FR32, P2-08): how often the baseline failure occurs. */
export function ReproductionPage({ api = liveReproductionApi }: { api?: ReproductionApi }) {
  const { id = '' } = useParams()
  const source = useDataSource()
  const live = source.kind === 'live'
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [tick, setTick] = useState(0)

  useEffect(() => {
    if (!live) return
    let current = true
    api.list(id).then(
      (items) => current && setLoaded({ items }),
      (error: unknown) => current && setLoaded({ error: error instanceof Error ? error : new Error(String(error)) }),
    )
    return () => {
      current = false
    }
  }, [api, id, live, tick])

  const items = loaded && 'items' in loaded ? loaded.items : []
  const running = items.some((t) => t.status === 'RUNNING')
  useEffect(() => {
    if (!running) return
    const timer = setInterval(() => setTick((n) => n + 1), POLL_MS)
    return () => clearInterval(timer)
  }, [running])

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="reproduction-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Reproduction trials · Investigation {id}</p>
        <h1 id="reproduction-title" className="courtroom-heading text-4xl">
          How often does it fail?
        </h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          A trial replays the same pinned scenario on the failing commit several times, each on a fresh sandbox and database
          clone, and counts how often the incident&apos;s exact failure occurs. The count comes from the trusted runner. A trial
          does not change the investigation, its reproduction status or its verdict.
        </p>
      </header>

      {!live ? (
        <p className="courtroom-panel p-4 text-sm" role="note">
          Reproduction trials need the live API: replays cannot be faked on fixture data.
        </p>
      ) : loaded === null ? (
        <Loading what="reproduction trials" />
      ) : 'error' in loaded ? (
        <ErrorState error={loaded.error} />
      ) : (
        <>
          {items.length === 0 ? (
            <p className="rounded border border-panel p-6 text-center text-parchment-dim">No reproduction trial yet.</p>
          ) : (
            <div className="space-y-4">
              {items.map((t) => (
                <TrialCard key={t.trial_id} trial={t} />
              ))}
            </div>
          )}
          {running ? null : items.length >= MAX_TRIALS ? (
            <p className="courtroom-panel p-4 text-sm" role="note">
              This investigation has reached the limit of {MAX_TRIALS} reproduction trials.
            </p>
          ) : (
            <StartForm
              onStart={async (runs) => {
                await api.start(id, runs)
                setTick((n) => n + 1)
              }}
            />
          )}
        </>
      )}
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/verdict`}>
        Back to the verdict
      </Link>
    </section>
  )
}

function TrialCard({ trial }: { trial: ReproductionTrial }) {
  const finished = trial.runs.filter((r) => r.status !== 'QUEUED').length
  const cls = trial.classification ? classificationCopy[trial.classification] : undefined
  return (
    <article className="courtroom-panel p-4" aria-label={`Trial ${trial.trial_id}`}>
      <p className="courtroom-eyebrow">
        Trial {trial.trial_id} · {trial.runs_requested} runs
      </p>
      {trial.status === 'RUNNING' ? (
        <p className="mt-2 text-sm" role="status">
          Running: {finished} of {trial.runs_requested} runs finished
        </p>
      ) : (
        <>
          <h2 className="courtroom-heading mt-1 text-2xl">{rateText(trial.rate)}</h2>
          {cls && (
            <p className="mt-1 text-sm">
              <span aria-hidden="true">{cls.icon} </span>
              {cls.word}
            </p>
          )}
          {trial.statement && <p className="mt-2 text-sm text-parchment-dim">{trial.statement}</p>}
        </>
      )}
      <ol className="mt-3 space-y-1 text-sm" aria-label="Runs">
        {trial.runs.map((r) => (
          <li key={r.run_no} className="flex flex-wrap gap-x-2">
            <span className="font-mono">Run {r.run_no}</span>
            <span>
              <span aria-hidden="true">{runCopy[r.status].icon} </span>
              {runCopy[r.status].word}
            </span>
            {r.reason && <span className="font-mono text-xs text-parchment-dim break-all">{r.reason}</span>}
          </li>
        ))}
      </ol>
    </article>
  )
}

function StartForm({ onStart }: { onStart: (runs: number) => Promise<void> }) {
  const [runs, setRuns] = useState('5')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    const n = Number(runs)
    if (!Number.isInteger(n) || n < MIN_RUNS || n > MAX_RUNS) {
      setMessage(`Choose ${MIN_RUNS} to ${MAX_RUNS} runs.`)
      return
    }
    setBusy(true)
    setMessage('')
    try {
      await onStart(n)
    } catch (err) {
      setMessage(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="courtroom-panel space-y-3 p-4" onSubmit={(e) => void submit(e)} noValidate>
      <h2 className="courtroom-heading text-xl">Repeat the baseline</h2>
      <div>
        <label htmlFor="trial-runs" className="text-sm">Runs</label>
        <input
          id="trial-runs"
          type="number"
          min={MIN_RUNS}
          max={MAX_RUNS}
          className="mt-1 w-24 rounded border border-parchment-dim/40 bg-night/60 px-2 py-1 font-mono text-sm"
          value={runs}
          onChange={(e) => setRuns(e.target.value)}
        />
      </div>
      {message && (
        <p role="alert" className="text-sm">
          {message}
        </p>
      )}
      <button type="submit" disabled={busy} className="rounded border border-candle px-3 py-1 text-sm text-candle disabled:opacity-50">
        Repeat the baseline
      </button>
    </form>
  )
}
