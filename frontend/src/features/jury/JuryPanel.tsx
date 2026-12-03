import { useEffect, useState } from 'react'

import type { SourceKind } from '../../api/source'
import { juryApiLive, overridesJudge, type JuryActionRequest, type JuryApi, type JuryRecord } from './juryApi'

type Props = {
  investigationId: string
  sourceKind: SourceKind
  /** The latest verdict's check names, offered for a comment or decision on one check. */
  checks: string[]
  api?: JuryApi
}

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; record: JuryRecord }

const MAX_REASON = 2000
const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** Jury panel (P2-05, §28.1): a human comments, accepts or rejects with a reason. Never the verdict. */
export function JuryPanel({ investigationId, sourceKind, checks, api = juryApiLive }: Props) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  const [action, setAction] = useState<JuryActionRequest['action']>('COMMENT')
  const [check, setCheck] = useState('')
  const [reason, setReason] = useState('')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string>()
  const live = sourceKind === 'live'

  useEffect(() => {
    if (!live) return
    let stop = false
    api.get(investigationId).then(
      (record) => !stop && setLoad({ kind: 'ready', record }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: message(err) }),
    )
    return () => {
      stop = true
    }
  }, [api, investigationId, live])

  async function submit() {
    const trimmed = reason.trim()
    if (!trimmed) return
    setSaving(true)
    setSaveError(undefined)
    try {
      await api.record(investigationId, check ? { action, reason: trimmed, check } : { action, reason: trimmed })
      setReason('')
      setLoad({ kind: 'ready', record: await api.get(investigationId) })
    } catch (err) {
      const text = message(err)
      setSaveError(text.includes('403') ? `${text}. Recording a decision needs review_patch (developer or admin).` : text)
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="courtroom-panel p-4" aria-labelledby="jury-title">
      <h2 id="jury-title" className="courtroom-heading text-xl">Jury</h2>
      <p className="mt-2 text-sm">
        A human reviewer may comment, accept or reject, always with a reason. Only the Judge issues the verdict: a
        decision that disagrees with it is an override, logged in the audit events and the evidence ledger, and the
        verdict, its checks and its certificate stay exactly as issued.
      </p>
      {!live ? (
        <p className="mt-3 text-sm text-parchment-dim">The jury needs the live API; fixture data has no verdict to review.</p>
      ) : load.kind === 'loading' ? (
        <p className="mt-3 text-sm">Loading the jury record…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="mt-3 text-sm">The jury record could not be read: {load.message}</p>
      ) : !load.record.judge ? (
        <p className="mt-3 text-sm text-parchment-dim">The Judge has issued no verdict to review yet.</p>
      ) : (
        <div className="mt-3 space-y-3 text-sm">
          <p>
            Judge's verdict: <strong>{load.record.judge.verdict}</strong> (attempt {load.record.judge.attempt_number}), as issued; the jury never changes it.
          </p>
          <p>Human decision: <strong>{load.record.human_decision}</strong></p>
          {load.record.actions.length > 0 && (
            <ol className="space-y-2" aria-label="Jury actions">
              {load.record.actions.map((a) => (
                <li key={a.jury_action_id} className="rounded border border-parchment-dim/40 p-2">
                  {a.overrides_judge && <span className="mr-2 rounded border border-candle px-1 text-xs text-candle">OVERRIDE</span>}
                  <strong>{a.action}</strong> by {a.actor_id}
                  {a.check && <> on <code>{a.check}</code></>} against the Judge's {a.judge_verdict} · ledger {a.ledger_entry}
                  <p className="mt-1 whitespace-pre-wrap">{a.reason}</p>
                </li>
              ))}
            </ol>
          )}
          <JuryForm
            verdict={load.record.judge.verdict}
            checks={checks}
            action={action}
            setAction={setAction}
            check={check}
            setCheck={setCheck}
            reason={reason}
            setReason={setReason}
            saving={saving}
            onSubmit={() => void submit()}
          />
          {saveError && <p role="alert">The action was not recorded: {saveError}</p>}
        </div>
      )}
    </section>
  )
}

type FormProps = {
  verdict: string
  checks: string[]
  action: JuryActionRequest['action']
  setAction: (a: JuryActionRequest['action']) => void
  check: string
  setCheck: (c: string) => void
  reason: string
  setReason: (r: string) => void
  saving: boolean
  onSubmit: () => void
}

function JuryForm({ verdict, checks, action, setAction, check, setCheck, reason, setReason, saving, onSubmit }: FormProps) {
  const override = overridesJudge(action, verdict)
  return (
    <form
      className="space-y-2"
      onSubmit={(e) => {
        e.preventDefault()
        onSubmit()
      }}
    >
      <label className="block">
        Decision
        <select
          aria-label="Decision"
          className="ml-2 rounded border border-parchment-dim/40 bg-night px-2 py-1"
          value={action}
          onChange={(e) => setAction(e.target.value as JuryActionRequest['action'])}
        >
          <option value="COMMENT">Comment only</option>
          <option value="ACCEPT">Accept the patch</option>
          <option value="REJECT">Reject the patch</option>
        </select>
      </label>
      {checks.length > 0 && (
        <label className="block">
          Check (optional)
          <select className="ml-2 rounded border border-parchment-dim/40 bg-night px-2 py-1" value={check} onChange={(e) => setCheck(e.target.value)}>
            <option value="">The whole verdict</option>
            {checks.map((c) => (
              <option key={c} value={c}>{c}</option>
            ))}
          </select>
        </label>
      )}
      {override && (
        <p role="note" className="rounded border border-candle p-2">
          This overrides the Judge's {verdict}. It is logged with your name and reason; the verdict and certificate do not change.
        </p>
      )}
      <label className="block">
        Reason (required, {reason.length} of {MAX_REASON})
        <textarea
          className="mt-1 block w-full rounded border border-parchment-dim/40 bg-night px-2 py-1"
          value={reason}
          maxLength={MAX_REASON}
          onChange={(e) => setReason(e.target.value)}
        />
      </label>
      <button type="submit" className="rounded border border-candle px-3 py-1 text-candle disabled:opacity-50" disabled={saving || reason.trim() === ''}>
        {saving ? 'Recording…' : 'Record'}
      </button>
    </form>
  )
}
