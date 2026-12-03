import { useEffect, useState } from 'react'

import type { SourceKind } from '../../api/source'
import { ledgerApiLive, type LedgerApi, type LedgerVerification } from './ledgerApi'

type Props = {
  investigationId: string
  sourceKind: SourceKind
  api?: LedgerApi
}

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; result: LedgerVerification }

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** Every status has an icon and a word, never color alone. */
const ICON: Record<LedgerVerification['status'], string> = {
  VALID: '✔',
  VALID_WITH_LEGACY_PREFIX: '✔',
  LEGACY_UNCHAINED: '!',
  EMPTY: '–',
  BROKEN: '✖',
}

/** Evidence ledger integrity (P2-28, A33.17): the hash chain recomputed by the server and the external anchor. */
export function LedgerIntegrity({ investigationId, sourceKind, api = ledgerApiLive }: Props) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [saving, setSaving] = useState(false)
  const [anchorError, setAnchorError] = useState<string>()
  const live = sourceKind === 'live'

  useEffect(() => {
    if (!live) return
    let stop = false
    api.verify(investigationId).then(
      (result) => !stop && setLoad({ kind: 'ready', result }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: message(err) }),
    )
    return () => {
      stop = true
    }
  }, [api, investigationId, live])

  async function anchor() {
    setSaving(true)
    setAnchorError(undefined)
    try {
      await api.anchor(investigationId)
      setLoad({ kind: 'ready', result: await api.verify(investigationId) })
    } catch (err) {
      const text = message(err)
      setAnchorError(text.includes('403') ? `${text}. Anchoring needs configure (admin).` : text)
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="courtroom-panel p-4" aria-labelledby="ledger-title">
      <h2 id="ledger-title" className="courtroom-heading text-xl">Ledger integrity</h2>
      <p className="mt-2 text-sm">
        Every evidence entry carries the hash of the entry before it, so a changed, removed or reordered entry shows up
        here. The head hash can be anchored in a file outside the database.
      </p>
      {!live ? (
        <p className="mt-3 text-sm text-parchment-dim">Ledger verification needs the live API; fixture data has no ledger to recompute.</p>
      ) : load.kind === 'loading' ? (
        <p className="mt-3 text-sm">Recomputing the hash chain…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="mt-3 text-sm">The ledger could not be verified: {load.message}</p>
      ) : (
        <div className="mt-3 space-y-2 text-sm">
          <p>
            <span aria-hidden="true" className="mr-2">{ICON[load.result.status]}</span>
            <strong>{load.result.status}</strong>
          </p>
          <p>{`${load.result.entries} entries, ${load.result.chained} hash-linked, ${load.result.legacy} written before the chain existed`}</p>
          {load.result.legacy > 0 && (
            <p>Entries written before the chain existed carry no hashes; their content is not proven.</p>
          )}
          {load.result.status === 'BROKEN' && load.result.failure && (
            <p role="alert" className="font-semibold">
              {`The first entry that does not verify is ${load.result.failure.entry_key}: ${load.result.failure.reason}`}
            </p>
          )}
          {load.result.head_hash && (
            <p>Head <code>{load.result.head_key}</code> <code className="break-all">{load.result.head_hash}</code></p>
          )}
          <p>
            {load.result.anchor.status === 'ANCHORED'
              ? `Anchor: ANCHORED at ${load.result.anchor.head_key ?? 'unknown'}`
              : `Anchor: ${load.result.anchor.status}${load.result.anchor.detail ? ` (${load.result.anchor.detail})` : ''}`}
          </p>
          {load.result.status !== 'BROKEN' && load.result.chained > 0 && (
            <button type="button" className="rounded border border-candle px-3 py-1 focus-visible:outline focus-visible:outline-2" onClick={anchor} disabled={saving}>
              {saving ? 'Anchoring…' : 'Anchor the head'}
            </button>
          )}
          {anchorError && <p role="alert">{anchorError}</p>}
          <ul className="list-disc space-y-1 pl-5 text-parchment-dim">
            {load.result.assumptions.map((a) => <li key={a}>{a}</li>)}
          </ul>
        </div>
      )}
    </section>
  )
}
