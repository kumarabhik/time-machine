import { useState } from 'react'

import type { SourceKind, Trial } from '../../api/source'
import { provenPatchId, requestDryRunFromApi, type PullRequestPlan, type RequestDryRun } from './pullRequestApi'

type Props = {
  verdict: string
  trial: Trial | undefined
  sourceKind: SourceKind
  request?: RequestDryRun
}

/** "Create PR (dry run)" on the verdict screen (P2-04, FR16). Shown only for PROVEN. */
export function PullRequestPanel({ verdict, trial, sourceKind, request = requestDryRunFromApi }: Props) {
  const [state, setState] = useState<
    { kind: 'idle' } | { kind: 'loading' } | { kind: 'done'; plan: PullRequestPlan } | { kind: 'error'; message: string }
  >({ kind: 'idle' })
  if (verdict !== 'PROVEN') return null
  const patchId = provenPatchId(trial)

  async function run(id: string) {
    setState({ kind: 'loading' })
    try {
      setState({ kind: 'done', plan: await request(id) })
    } catch (err) {
      setState({ kind: 'error', message: err instanceof Error ? err.message : String(err) })
    }
  }

  return (
    <section className="courtroom-panel p-4" aria-labelledby="pull-request-title">
      <h2 id="pull-request-title" className="courtroom-heading text-xl">Pull request</h2>
      <p className="mt-2 text-sm">
        A human approves the pull request; Time Machine never merges. A dry run shows the exact branch, commit and
        description that would be sent, records who asked, and sends nothing.
      </p>
      {sourceKind !== 'live' ? (
        <p className="mt-3 text-sm text-parchment-dim">Pull requests need the live API; fixture data has no patch to propose.</p>
      ) : !patchId ? (
        <p className="mt-3 text-sm text-parchment-dim">The trial does not name a PROVEN patch, so there is nothing to propose.</p>
      ) : (
        <button
          type="button"
          className="mt-3 rounded border border-candle px-3 py-1 text-sm text-candle disabled:opacity-50"
          disabled={state.kind === 'loading'}
          onClick={() => void run(patchId)}
        >
          {state.kind === 'loading' ? 'Building the dry run…' : 'Create PR (dry run)'}
        </button>
      )}
      {state.kind === 'error' && (
        <p role="alert" className="mt-3 text-sm">
          The pull request was not prepared: {state.message}
          {state.message.includes('403') && ' Creating a pull request needs an explicit create_pr grant (design §18.2).'}
        </p>
      )}
      {state.kind === 'done' && <PlanView plan={state.plan} />}
    </section>
  )
}

function PlanView({ plan }: { plan: PullRequestPlan }) {
  return (
    <div className="mt-4 space-y-3 text-sm" aria-label="Dry-run pull request">
      <p className="rounded border border-candle/50 p-3">
        {plan.sent ? <>Sent as pull request #{plan.number}</> : <strong>DRY RUN: nothing was sent to GitHub.</strong>}
      </p>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1">
        <dt className="text-parchment-dim">Repository</dt>
        <dd className="font-mono">{plan.repository ?? 'not configured'}</dd>
        <dt className="text-parchment-dim">Branch</dt>
        <dd className="font-mono">{plan.branch} → {plan.base_branch}</dd>
        <dt className="text-parchment-dim">Base commit</dt>
        <dd className="break-all font-mono">{plan.base_commit}</dd>
        <dt className="text-parchment-dim">Tree hash</dt>
        <dd className="break-all font-mono">{plan.commit.tree_hash}</dd>
        <dt className="text-parchment-dim">Requested by</dt>
        <dd>
          {plan.approval.approved_by} at {plan.approval.approved_at} (ledger {plan.approval.ledger_entry})
        </dd>
      </dl>
      <h3 className="courtroom-heading text-lg">{plan.title}</h3>
      <pre className="overflow-x-auto whitespace-pre-wrap rounded border border-parchment-dim/20 p-3 font-mono text-xs">{plan.body}</pre>
      <h3 className="courtroom-heading text-lg">Files</h3>
      {plan.commit.files.map((file) => (
        <details key={file.path} className="rounded border border-parchment-dim/20 p-2">
          <summary className="font-mono">
            {file.path} <span className="text-parchment-dim">sha256 {file.sha256.slice(0, 12)}…</span>
          </summary>
          <pre className="mt-2 overflow-x-auto font-mono text-xs">{file.content}</pre>
        </details>
      ))}
    </div>
  )
}
