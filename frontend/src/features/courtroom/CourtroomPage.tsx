import { useEffect, useMemo, useState } from 'react'
import { Link, useParams } from 'react-router-dom'

import type { EventStreamState, InvestigationEvent } from '../../api/investigationEvents'
import { useDataSource } from '../../api/dataSourceCtx'
import type { DataSource } from '../../api/source'
import { useAsync } from '../../api/useAsync'
import { ProvenanceBadge, type AgentRecordingOrigin } from '../../components/ProvenanceBadge'
import { Empty, Loading } from '../../components/States'
import { plainEnglishReason } from '../../lib/verdictCopy'
import './courtroom.css'

const stages = ['detective', 'defense', 'prosecutor', 'judge'] as const
type Stage = (typeof stages)[number]

const stageNames: Record<Stage, string> = {
  detective: 'Detective',
  defense: 'Defense',
  prosecutor: 'Prosecutor',
  judge: 'Judge',
}

const stateWords = {
  PASS: { icon: '✓', word: 'Pass' },
  FAIL: { icon: '×', word: 'Fail' },
  MISSING: { icon: '○', word: 'Missing evidence' },
  ERROR: { icon: '!', word: 'Error' },
} as const

interface CourtroomSnapshot {
  id: string
  source: DataSource
  events: InvestigationEvent[]
  connection: EventStreamState
  streamError: Error | null
}

function emptySnapshot(id: string, source: DataSource): CourtroomSnapshot {
  return { id, source, events: [], connection: 'connecting', streamError: null }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function textField(payload: Record<string, unknown>, ...names: string[]): string | undefined {
  for (const name of names) {
    const value = payload[name]
    if (typeof value === 'string' && value.length > 0) return value
  }
  return undefined
}

function nonNegativeInteger(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : undefined
}

function stageForEvent(event: InvestigationEvent): Stage | undefined {
  if (event.event_type === 'agent_message') {
    const role = textField(event.payload, 'role', 'agent', 'speaker')?.toLowerCase()
    return stages.find((stage) => stage === role)
  }
  if (event.event_type === 'status') {
    const target = textField(event.payload, 'to')?.toUpperCase()
    const targetStages: Record<string, Stage> = {
      ANALYZING: 'detective',
      GENERATING_PATCH: 'defense',
      VALIDATING: 'judge',
    }
    if (target && targetStages[target]) return targetStages[target]
    const stage = textField(event.payload, 'stage', 'active_stage')?.toLowerCase()
    return stages.find((name) => name === stage)
  }
  if (event.event_type === 'patch') return 'defense'
  if (event.event_type === 'verdict') return 'judge'
  return undefined
}

function stageForInvestigationState(state: string): Stage | undefined {
  const stateStages: Record<string, Stage> = {
    ANALYZING: 'detective',
    GENERATING_PATCH: 'defense',
    VALIDATING: 'judge',
  }
  return stateStages[state]
}

function recordingOrigin(payload: Record<string, unknown>): string | undefined {
  const recording = isRecord(payload.recording) ? payload.recording : undefined
  return typeof recording?.origin === 'string' ? recording.origin : undefined
}

function originLabel(payload: Record<string, unknown>, provenance: InvestigationEvent['provenance']): string {
  const origin = recordingOrigin(payload)
  if (origin === 'hand-authored') return 'SCRIPTED'
  if (typeof origin === 'string' && origin.length > 0) return origin
  return provenance === 'LIVE' && !isRecord(payload.recording)
    ? 'live model call (no recording)'
    : 'Origin not recorded'
}

function StateLabel({ value }: { value: unknown }) {
  if (typeof value !== 'string' || !(value in stateWords)) {
    return <span data-state-badge className="courtroom-state">○ State not reported</span>
  }
  const state = value as keyof typeof stateWords
  const presentation = stateWords[state]
  return (
    <span data-state-badge className="courtroom-state" aria-label={`Case state: ${presentation.word}`}>
      <span aria-hidden="true">{presentation.icon}</span> {presentation.word}
    </span>
  )
}

function EventContent({ event, hypotheses }: { event: InvestigationEvent; hypotheses?: unknown[] }) {
  const payload = event.payload
  switch (event.event_type) {
    case 'agent_message': {
      const role = textField(payload, 'role', 'agent', 'speaker') ?? 'Agent'
      const message = textField(payload, 'message', 'content', 'text')
        ?? (role.toLowerCase() === 'defense' ? textField(payload, 'summary') : undefined)
        ?? 'Agent response recorded.'
      const origin = recordingOrigin(payload)
      const provenance = event.provenance
      const knownOrigin: AgentRecordingOrigin | undefined =
        origin === 'hand-authored' || origin === 'live-recorded' ? origin : undefined
      const recording = isRecord(payload.recording) ? payload.recording : undefined
      return (
        <div className="space-y-2">
          <p className="font-semibold">{role}</p>
          <p className="whitespace-pre-wrap text-sm">{message}</p>
          {role.toLowerCase() === 'prosecutor' && (
            <p className="text-xs text-parchment-dim">
              Accepted cases: {nonNegativeInteger(payload.accepted) ?? 'not reported'}
              {' · '}Rejected cases: {nonNegativeInteger(payload.rejected) ?? 'not reported'}
              {' · '}Varied cases: {nonNegativeInteger(payload.varied) ?? 'not reported'}
            </p>
          )}
          {role.toLowerCase() === 'detective' && (
            <div className="space-y-1 text-xs text-parchment-dim">
              <p>
                Hypotheses recorded: {nonNegativeInteger(payload.hypotheses)
                  ?? (Array.isArray(payload.hypotheses) ? payload.hypotheses.length : 'not reported')}
              </p>
              {hypotheses && hypotheses.length > 0 && (
                <ul className="list-disc space-y-1 pl-5">
                  {hypotheses.filter(isRecord).map((hypothesis, index) => {
                    const id = textField(hypothesis, 'id') ?? `Hypothesis ${index + 1}`
                    const summary = textField(hypothesis, 'hypothesis')
                    if (!summary) return null
                    return (
                      <li key={id}>
                        <strong>{id} · {summary}</strong>
                        {textField(hypothesis, 'observation') && (
                          <p>Observation: {textField(hypothesis, 'observation')}</p>
                        )}
                      </li>
                    )
                  })}
                </ul>
              )}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2 text-xs">
            {provenance ? (
              <ProvenanceBadge provenance={provenance} origin={knownOrigin} />
            ) : (
              <span className="courtroom-origin">Provenance not recorded</span>
            )}
            <span className="courtroom-origin">Origin: {originLabel(payload, event.provenance)}</span>
          </div>
          {recording && (
            <p className="text-xs text-parchment-dim">
              Recording model: {textField(recording, 'model') ?? 'Not recorded'}
              {' · '}Recorded at: {textField(recording, 'recorded_at') ?? 'Not recorded'}
            </p>
          )}
        </div>
      )
    }
    case 'status': {
      const from = textField(payload, 'from')
      const to = textField(payload, 'to')
      const status = textField(payload, 'investigation_status')
      const reason = textField(payload, 'reason')
      return (
        <div>
          <p>{from && to ? `${from} → ${to}` : to ?? 'Status updated'}</p>
          {status && <p className="text-xs text-parchment-dim">Investigation: {status}</p>}
          {reason && <p className="text-xs text-parchment-dim">Reason: {reason}</p>}
        </div>
      )
    }
    case 'feasibility': {
      const feasibility = isRecord(payload.feasibility) ? payload.feasibility : undefined
      if (!feasibility) return <p>Feasibility details are not recorded.</p>
      const reasons = Array.isArray(feasibility.reasons) ? feasibility.reasons.filter(isRecord) : []
      return (
        <div className="space-y-1">
          <p>{textField(feasibility, 'message') ?? 'Feasibility was evaluated.'}</p>
          <p className="text-xs text-parchment-dim">
            Replay: {feasibility.can_replay === true ? 'available' : feasibility.can_replay === false ? 'unavailable' : 'not reported'}
            {' · '}Fidelity: {textField(feasibility, 'fidelity') ?? 'not reported'}
            {feasibility.requires_confirmation === true ? ' · Confirmation required' : ''}
          </p>
          {reasons.map((reason, index) => (
            <p className="text-xs text-parchment-dim" key={`${String(reason.input)}-${index}`}>
              {textField(reason, 'input') ?? 'Input'}: {textField(reason, 'status') ?? 'status not reported'}
              {textField(reason, 'effect') ? ` · ${textField(reason, 'effect')}` : ''}
            </p>
          ))}
        </div>
      )
    }
    case 'replay_result': {
      const runType = textField(payload, 'run_type')
      if (runType === 'PREVIOUS_COMMIT') {
        return (
          <div className="space-y-1">
            <p>{runType}: {textField(payload, 'result') ?? 'result not reported'}</p>
            <p className="text-xs text-parchment-dim">Reason: {textField(payload, 'reason') ?? 'not reported'}</p>
            <p className="font-mono text-xs text-parchment-dim">Commit: {textField(payload, 'commit') ?? 'not recorded'}</p>
          </div>
        )
      }
      const signature = isRecord(payload.signature) ? payload.signature : undefined
      const location = signature && isRecord(signature.location) ? signature.location : undefined
      return (
        <div className="space-y-1">
          <p>
            {runType ?? 'Replay'}: {textField(payload, 'reproduction_status') ?? 'reproduction not reported'}
            {' · '}{textField(signature ?? {}, 'outcome_class') ?? 'Outcome not reported'}
          </p>
          <p className="text-xs text-parchment-dim">
            {textField(signature ?? {}, 'operation') ?? 'Operation not reported'}
            {' · '}Run: {textField(payload, 'sandbox_run_id') ?? 'not recorded'}
            {' · '}Duration: {nonNegativeInteger(payload.duration_ms) ?? 'not reported'} ms
          </p>
          {textField(signature ?? {}, 'error_type') && (
            <p className="text-xs">{textField(signature ?? {}, 'error_type')}</p>
          )}
          {location && (
            <p className="text-xs text-parchment-dim">
              {textField(location, 'file') ?? 'File not recorded'}:{nonNegativeInteger(location.line) ?? 'line not recorded'}
            </p>
          )}
          {textField(signature ?? {}, 'commit_sha') && (
            <p className="font-mono text-xs text-parchment-dim">Commit: {textField(signature ?? {}, 'commit_sha')}</p>
          )}
        </div>
      )
    }
    case 'patch': {
      const attempt = nonNegativeInteger(payload.attempt) ?? nonNegativeInteger(payload.attempt_number)
      return (
        <p>
          Patch attempt {attempt ?? 'not reported'}:
          {' '}{textField(payload, 'status') ?? 'status not reported'}
        </p>
      )
    }
    case 'case_result': {
      if (payload.suite === 'holdout') {
        const total = nonNegativeInteger(payload.total)
        const passed = nonNegativeInteger(payload.passed)
        const failed = nonNegativeInteger(payload.failed)
        return (
          <p className="text-sm">
            Holdouts: {total ?? 'not reported'} total, {passed ?? 'not reported'} passed, {failed ?? 'not reported'} failed
          </p>
        )
      }
      return (
        <div className="flex flex-wrap items-center gap-3">
          <span className="font-mono">{textField(payload, 'case_id') ?? 'Case'}</span>
          <StateLabel value={payload.state} />
          {textField(payload, 'outcome_class') && <span>{textField(payload, 'outcome_class')}</span>}
        </div>
      )
    }
    case 'verdict':
      return <p>Judge result: {textField(payload, 'verdict', 'headline') ?? 'Not reported'}</p>
    case 'error':
      return <p role="alert">{textField(payload, 'message', 'error') ?? 'The service reported an error.'}</p>
    default:
      return <p>{event.event_type.replaceAll('_', ' ')} event recorded.</p>
  }
}

function connectionMessage(state: EventStreamState): string {
  switch (state) {
    case 'connecting': return 'Connecting to trial events.'
    case 'connected': return 'Trial event stream connected.'
    case 'polling': return 'Polling fallback active while the event stream reconnects.'
    case 'reconnecting': return 'Reconnecting to trial events.'
    case 'error': return 'Trial events are temporarily unavailable.'
  }
}

/** Live trial seats and the persisted event stream (U04, design §28.6). */
export function CourtroomPage() {
  const { id = '' } = useParams()
  const source = useDataSource()
  const investigation = useAsync(() => source.getInvestigation(id), [source, id])
  const trialState = useAsync(() => source.getTrial(id), [source, id])
  const hypotheses = trialState.status === 'ready' ? trialState.data.hypotheses : undefined
  const [snapshot, setSnapshot] = useState<CourtroomSnapshot>(() => emptySnapshot(id, source))
  const [cancelBusy, setCancelBusy] = useState(false)
  const [cancelMessage, setCancelMessage] = useState<string | null>(null)
  const currentSnapshot = snapshot.id === id && snapshot.source === source ? snapshot : emptySnapshot(id, source)
  const { events, connection, streamError } = currentSnapshot

  useEffect(() => {
    return source.watchInvestigationEvents(id, {
      onEvent: (event) => {
        setSnapshot((previous) => {
          const current = previous.id === id && previous.source === source ? previous : emptySnapshot(id, source)
          const events = current.events
          if (events.some((known) => known.sequence === event.sequence)) return current
          return { ...current, events: [...events, event].sort((left, right) => left.sequence - right.sequence) }
        })
      },
      onState: (state, error) => {
        setSnapshot((previous) => {
          const current = previous.id === id && previous.source === source ? previous : emptySnapshot(id, source)
          return {
            ...current,
            connection: state,
            streamError: state === 'error' ? error ?? new Error('Unknown event stream error.') : null,
          }
        })
      },
    })
  }, [id, source])

  const activeStage = useMemo(() => {
    for (let index = events.length - 1; index >= 0; index -= 1) {
      const event = events[index]
      if (event) {
        const stage = stageForEvent(event)
        if (stage) return stage
      }
    }
    return investigation.status === 'ready'
      ? stageForInvestigationState(investigation.data.state)
      : undefined
  }, [events, investigation])
  const terminalState = investigation.status === 'ready'
    && ['UNRESOLVED', 'FAILED', 'INCONCLUSIVE', 'COMPLETED', 'CANCELLED', 'CANCELLING'].includes(investigation.data.state)
    ? investigation.data.state
    : undefined
  const eventReason = [...events].reverse().find((event) => event.event_type === 'status'
    && typeof event.payload.reason === 'string')?.payload.reason
  const failureReason = investigation.status === 'ready' && typeof investigation.data.failure_reason === 'string'
    ? investigation.data.failure_reason
    : typeof eventReason === 'string' ? eventReason : undefined

  async function cancelRun() {
    setCancelBusy(true)
    setCancelMessage(null)
    try {
      const updated = await source.cancelInvestigation(id)
      setCancelMessage(`Cancellation accepted. Investigation state: ${updated.state}.`)
    } catch (error) {
      const code = typeof error === 'object' && error !== null && 'code' in error ? error.code : undefined
      setCancelMessage(code === 'NOT_YOUR_INVESTIGATION'
        ? 'This investigation belongs to another session. You cannot cancel it.'
        : 'The cancellation request could not be completed. Check the connection and try again.')
    } finally {
      setCancelBusy(false)
    }
  }

  return (
    <section className="courtroom-screen space-y-6" aria-labelledby="courtroom-title">
      <header className="space-y-2">
        <p className="courtroom-eyebrow">Investigation {id}</p>
        <h1 id="courtroom-title" className="courtroom-heading text-4xl">The Courtroom</h1>
        <p className="max-w-3xl text-sm text-parchment-dim">
          Follow the observed investigation stages. Agent messages are commentary; the deterministic Judge records the verdict.
        </p>
        <p className="courtroom-feed-label" role="note">
          {source.kind === 'fixtures' ? 'SCRIPTED FIXTURE FEED - illustrative events, not a live trial' : 'LIVE API EVENT FEED'}
        </p>
        {source.kind === 'live' && investigation.status === 'ready' && !terminalState && (
          <div className="flex flex-wrap items-center gap-3">
            <button type="button" onClick={cancelRun} disabled={cancelBusy}
              className="rounded border border-seal px-3 py-1 text-sm text-seal disabled:opacity-50">
              Cancel investigation
            </button>
            {cancelMessage && <p role="alert" className="text-sm">{cancelMessage}</p>}
          </div>
        )}
      </header>

      <section className="courtroom-panel p-4" aria-labelledby="seats-title">
        <h2 id="seats-title" className="courtroom-heading text-xl">Court seats</h2>
        <ol className="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-4" aria-label="Trial stages">
          {stages.map((stage) => {
            const active = stage === activeStage
            return (
              <li
                key={stage}
                aria-current={active ? 'step' : undefined}
                aria-label={`${stageNames[stage]} ${active ? 'Active stage' : 'Waiting'}`}
                className={`courtroom-seat ${active ? 'courtroom-seat--active' : ''}`}
              >
                <span aria-hidden="true">{active ? '✦' : '○'}</span>
                <span>{stageNames[stage]}</span>
                <span className="courtroom-seat-state">{active ? 'Active stage' : 'Waiting'}</span>
              </li>
            )
          })}
        </ol>
      </section>

      {terminalState && (
        <section className="courtroom-panel p-4" aria-label="Why the investigation ended">
          <h2 className="courtroom-heading text-xl">Why the investigation ended</h2>
          <p className="mt-2 text-sm">
            {failureReason
              ? plainEnglishReason(failureReason)
              : `The investigation ended ${terminalState}; the API did not report a specific reason.`}
          </p>
        </section>
      )}

      <section className="courtroom-panel p-4" aria-labelledby="events-title">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="events-title" className="courtroom-heading text-xl">Trial log</h2>
          <span className="courtroom-connection" role="status">{connectionMessage(connection)}</span>
        </div>
        {streamError && (
          <p className="mt-3 rounded border border-seal/60 p-3 text-sm" role="alert">
            {streamError.message}
          </p>
        )}
        {events.length === 0 && connection === 'connecting' && <Loading what="trial events" />}
        {events.length === 0 && connection !== 'connecting' && (
          <div className="mt-4"><Empty>No trial events have been recorded.</Empty></div>
        )}
        {events.length > 0 && (
          <ol className="mt-4 space-y-3" role="log" aria-label="Trial event log" aria-live="polite">
            {events.map((event) => (
              <li key={event.sequence} className="courtroom-event">
                <div className="flex flex-wrap items-center gap-2 text-xs text-parchment-dim">
                  <span className="font-mono">#{event.sequence}</span>
                  <span className="courtroom-event-type">
                    {event.event_type.replaceAll('_', ' ')}
                  </span>
                </div>
                <div className="mt-2"><EventContent event={event} hypotheses={hypotheses} /></div>
              </li>
            ))}
          </ol>
        )}
      </section>

      <nav className="flex flex-wrap gap-4 text-sm" aria-label="Investigation screens">
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/verdict`}>
          View the case report
        </Link>
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/split-timeline`}>
          View the split timeline
        </Link>
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/counterfactual`}>
          View the counterfactual
        </Link>
      </nav>
    </section>
  )
}
