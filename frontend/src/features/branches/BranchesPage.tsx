import { useEffect, useState, type FormEvent } from 'react'
import { Link, useParams } from 'react-router-dom'

import { useDataSource } from '../../api/dataSourceCtx'
import { FidelityBadge } from '../../components/Badges'
import { ErrorState, Loading } from '../../components/States'
import {
  comparisonCopy,
  describeDelta,
  isPending,
  liveBranchApi,
  MAX_BRANCHES,
  statusCopy,
  type Branch,
  type BranchApi,
  type CreateBranchRequest,
} from './branchApi'
import '../courtroom/courtroom.css'

const POLL_MS = 3000
const SHA = /^[0-9a-f]{40}$/

type Loaded = { items: Branch[] } | { error: Error }

/** Branching timelines (design §24.2, P2-01): the same scenario replayed with one factor changed. */
export function BranchesPage({ api = liveBranchApi }: { api?: BranchApi }) {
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
  const pending = items.some(isPending)
  useEffect(() => {
    if (!pending) return
    const timer = setInterval(() => setTick((n) => n + 1), POLL_MS)
    return () => clearInterval(timer)
  }, [pending])

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="branches-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Branching timelines · Investigation {id}</p>
        <h1 id="branches-title" className="courtroom-heading text-4xl">
          What if one thing were different?
        </h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          Each branch replays the same scenario, fixture, seed and clock with exactly one factor changed: another commit, or one
          change to the failing request. The result is the trusted runner&apos;s observation compared with the incident&apos;s failure
          signature. No AI judges a branch.
        </p>
      </header>

      {!live ? (
        <p className="courtroom-panel p-4 text-sm" role="note">
          Branching timelines need the live API: a replay cannot be faked on fixture data.
        </p>
      ) : loaded === null ? (
        <Loading what="branches" />
      ) : 'error' in loaded ? (
        <ErrorState error={loaded.error} />
      ) : (
        <>
          <p className="text-sm text-parchment-dim">{items.length} of {MAX_BRANCHES} branches used</p>
          {items.length === 0 ? (
            <p className="rounded border border-panel p-6 text-center text-parchment-dim">No branches yet. Ask for one below.</p>
          ) : (
            <ol className="grid gap-4 lg:grid-cols-2" aria-label="Branches">
              {items.map((b) => (
                <BranchCard key={b.branch_id} branch={b} />
              ))}
            </ol>
          )}
          {items.length >= MAX_BRANCHES ? (
            <p className="courtroom-panel p-4 text-sm" role="note">
              This investigation has reached the limit of {MAX_BRANCHES} branches.
            </p>
          ) : (
            <BranchForm
              onSubmit={async (body) => {
                await api.create(id, body)
                setTick((n) => n + 1)
              }}
            />
          )}
        </>
      )}
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/counterfactual`}>
        Compare the three timelines
      </Link>
    </section>
  )
}

function BranchCard({ branch }: { branch: Branch }) {
  const result = branch.result
  return (
    <li className="courtroom-panel min-w-0 list-none p-4" aria-label={`Branch ${branch.label}`}>
      <p className="courtroom-eyebrow">{branch.kind === 'COMMIT' ? 'Other commit' : 'Changed request'}</p>
      <h2 className="courtroom-heading mt-1 text-2xl break-words">{branch.label}</h2>
      <p className="mt-1 break-all font-mono text-xs">{describeDelta(branch)}</p>
      <p className="mt-2 text-sm" role="status">
        {statusCopy[branch.status]}
      </p>
      {result && (
        <div className="mt-3 rounded border border-parchment-dim/30 p-3 text-sm">
          <p>
            <span aria-hidden="true">{comparisonCopy[result.comparison].icon} </span>
            {comparisonCopy[result.comparison].text}
          </p>
          <p className="mt-2 font-mono text-xs text-parchment-dim">
            {result.reason}
            {result.http_status ? ` · HTTP ${result.http_status}` : ''}
          </p>
        </div>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <FidelityBadge value={branch.fidelity} />
      </div>
      {branch.assumptions && branch.assumptions.length > 0 && (
        <details className="mt-3 text-sm">
          <summary>Assumptions</summary>
          <ul className="mt-1 list-disc space-y-1 pl-5">
            {branch.assumptions.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ul>
        </details>
      )}
    </li>
  )
}

function BranchForm({ onSubmit }: { onSubmit: (body: CreateBranchRequest) => Promise<void> }) {
  const [kind, setKind] = useState<'COMMIT' | 'REQUEST_OVERRIDE'>('COMMIT')
  const [label, setLabel] = useState('')
  const [commit, setCommit] = useState('')
  const [path, setPath] = useState('')
  const [body, setBody] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)

  function build(): CreateBranchRequest | string {
    const name = label.trim()
    if (!name) return 'Give the branch a label.'
    if (kind === 'COMMIT') {
      if (!SHA.test(commit)) return 'The commit must be 40 lowercase hex characters.'
      return { kind, label: name, commit_sha: commit }
    }
    const override: { path?: string; body?: unknown } = {}
    if (path.trim()) {
      if (!path.startsWith('/')) return 'The path must start with /.'
      override.path = path.trim()
    }
    if (body.trim()) {
      try {
        override.body = JSON.parse(body)
      } catch {
        return 'The body is not valid JSON.'
      }
    }
    if (Object.keys(override).length === 0) return 'Change at least the path or the body.'
    return { kind, label: name, request_override: override }
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    const request = build()
    if (typeof request === 'string') {
      setMessage(request)
      return
    }
    setBusy(true)
    setMessage('')
    try {
      await onSubmit(request)
      setLabel('')
      setCommit('')
      setPath('')
      setBody('')
    } catch (err) {
      setMessage(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  const field = 'mt-1 w-full rounded border border-parchment-dim/40 bg-night/60 px-2 py-1 font-mono text-sm'
  return (
    <form className="courtroom-panel space-y-3 p-4" onSubmit={(e) => void submit(e)} noValidate>
      <h2 className="courtroom-heading text-xl">Ask for a branch</h2>
      <div>
        <label htmlFor="branch-kind" className="text-sm">Change</label>
        <select id="branch-kind" className={field} value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}>
          <option value="COMMIT">Another commit</option>
          <option value="REQUEST_OVERRIDE">The failing request</option>
        </select>
      </div>
      <div>
        <label htmlFor="branch-label" className="text-sm">Label</label>
        <input id="branch-label" className={field} maxLength={80} value={label} onChange={(e) => setLabel(e.target.value)} />
      </div>
      {kind === 'COMMIT' ? (
        <div>
          <label htmlFor="branch-commit" className="text-sm">Commit</label>
          <input id="branch-commit" className={field} value={commit} onChange={(e) => setCommit(e.target.value)} placeholder="40-character commit id" />
        </div>
      ) : (
        <>
          <div>
            <label htmlFor="branch-path" className="text-sm">Path (optional)</label>
            <input id="branch-path" className={field} value={path} onChange={(e) => setPath(e.target.value)} placeholder="/api/payments" />
          </div>
          <div>
            <label htmlFor="branch-body" className="text-sm">Body (a JSON merge patch)</label>
            <textarea id="branch-body" className={field} rows={3} value={body} onChange={(e) => setBody(e.target.value)} />
          </div>
        </>
      )}
      {message && (
        <p role="alert" className="text-sm">
          {message}
        </p>
      )}
      <button type="submit" disabled={busy} className="rounded border border-candle px-3 py-1 text-sm text-candle disabled:opacity-50">
        Replay this branch
      </button>
    </form>
  )
}
