import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'

import type { FeasibilityReport, InputStatus, Investigation } from '../../api/client'
import { useDataSource } from '../../api/dataSourceCtx'
import { useAsync } from '../../api/useAsync'
import { ApiRequestError } from '../../api/source'
import { FidelityBadge } from '../../components/Badges'
import { ErrorState, Loading } from '../../components/States'

const statusWord: Record<InputStatus, { icon: string; word: string; cls: string }> = {
  CAPTURED: { icon: '●', word: 'Captured', cls: 'text-proven' },
  REDACTED: { icon: '▒', word: 'Redacted', cls: 'text-parchment' },
  INFERRED: { icon: '◐', word: 'Inferred', cls: 'text-candle' },
  SYNTHETIC: { icon: '◌', word: 'Synthetic', cls: 'text-candle' },
  MISSING: { icon: '○', word: 'Missing', cls: 'text-seal' },
}

/** Feasibility (U09, design §33.11, §34.7): what was captured, before any sandbox starts. */
export function FeasibilityPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const [approved, setApproved] = useState<Investigation | null>(null)
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<Error | null>(null)
  const state = useAsync(
    async () => ({ report: await source.getFeasibility(id), investigation: await source.getInvestigation(id) }),
    [source, id],
  )

  if (state.status === 'loading') return <Loading what="feasibility" />
  if (state.status === 'error') return <ErrorState error={state.error} />
  const { report, investigation } = state.data
  const current = approved ?? investigation

  async function proceed() {
    setBusy(true)
    setActionError(null)
    try {
      setApproved(await source.proceedApproximate(id))
    } catch (e) {
      if (e instanceof ApiRequestError && e.code === 'NOT_YOUR_INVESTIGATION') {
        setActionError(new Error('This investigation belongs to another session. You cannot add context to it.'))
      } else {
        setActionError(new Error('The context request could not be completed. Check the connection and try again.'))
      }
    } finally {
      setBusy(false)
    }
  }

  const canApprove = report.can_replay && report.requires_confirmation && current.state === 'WAITING_FOR_CONTEXT'
  return (
    <section aria-labelledby="feasibility-title" className="space-y-6">
      <header className="flex flex-wrap items-center gap-3">
        <h1 id="feasibility-title" className="font-display text-2xl text-parchment">
          What was captured
        </h1>
        <FidelityBadge value={report.fidelity} />
        <span className="ml-auto font-mono text-xs text-parchment-dim">
          {current.id} · {current.state}
        </span>
      </header>

      <p className="rounded border border-panel bg-panel p-4 text-sm">{report.message}</p>

      <Inputs report={report} />

      {!report.can_replay && (
        <p role="note" className="rounded border border-ghost/60 p-4 text-sm text-ghost">
          👻 Evidence only: this incident can't be replayed until the missing inputs are provided. No replay-validation
          claim is possible.
        </p>
      )}
      {canApprove && (
        <div className="space-y-2">
          <button
            type="button"
            onClick={proceed}
            disabled={busy}
            className="rounded border border-candle px-4 py-2 text-sm text-candle hover:bg-candle/10 disabled:opacity-50"
          >
            Proceed with approximate replay
          </button>
          <p className="text-xs text-parchment-dim">
            The verdict will say the replay was approximate and list every assumption above.
          </p>
        </div>
      )}
      {approved && (
        <p role="status" className="text-sm text-proven">
          ✓ Approved. The replay plan is being rebuilt ({approved.state}).
        </p>
      )}
      {actionError && <p role="alert" className="rounded border border-seal/60 p-4 text-sm">{actionError.message}</p>}
      <Link className="text-sm text-candle underline underline-offset-4" to={`/investigations/${id}/courtroom`}>
        Open the courtroom
      </Link>
    </section>
  )
}

function Inputs({ report }: { report: FeasibilityReport }) {
  return (
    <table className="w-full text-left text-sm">
      <caption className="sr-only">Replay inputs and how each was obtained</caption>
      <thead className="text-xs uppercase tracking-wide text-parchment-dim">
        <tr>
          <th scope="col" className="py-2">Input</th>
          <th scope="col">Status</th>
          <th scope="col">Needed</th>
          <th scope="col">Note</th>
        </tr>
      </thead>
      <tbody>
        {report.inputs.map((input) => {
          const s = statusWord[input.status]
          return (
            <tr key={input.name} className="border-t border-panel">
              <th scope="row" className="py-2 font-mono font-normal">
                {input.name}
              </th>
              <td data-state-badge className={s.cls}>
                <span aria-hidden="true">{s.icon}</span> {s.word}
              </td>
              <td>{input.required ? 'Required' : input.on_code_path ? 'On the failing path' : 'Not used'}</td>
              <td className="text-parchment-dim">{input.note ?? ''}</td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
