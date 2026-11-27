import { useEffect, useMemo, useState } from 'react'
import { Link, useParams } from 'react-router-dom'

import type { EventStreamState, InvestigationEvent } from '../../api/investigationEvents'
import { useDataSource } from '../../api/dataSourceCtx'
import type { DataSource } from '../../api/source'
import { ProvenanceBadge, type AgentRecordingOrigin } from '../../components/ProvenanceBadge'
import { Empty, Loading } from '../../components/States'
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

function countField(payload: Record<string, unknown>): number | undefined {
  const value = payload.holdout_count
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : undefined
}

function stageForEvent(event: InvestigationEvent): Stage | undefined {
  if (event.event_type === 'agent_message') {
    const role = textField(event.payload, 'role', 'agent', 'speaker')?.toLowerCase()
    return stages.find((stage) => stage === role)
  }
  if (event.event_type === 'status') {
    const stage = textField(event.payload, 'stage', 'active_stage')?.toLowerCase()
    return stages.find((name) => name === stage)
  }
  if (event.event_type === 'patch') return 'defense'
  if (event.event_type === 'verdict') return 'judge'
  return undefined
}

function recordingOrigin(payload: Record<string, unknown>): string | undefined {
  const recording = isRecord(payload.recording) ? payload.recording : undefined
  return typeof recording?.origin === 'string' ? recording.origin : undefined
}

function originLabel(payload: Record<string, unknown>): string {
  const origin = recordingOrigin(payload)
  if (origin === 'hand-authored') return 'SCRIPTED'
  return typeof origin === 'string' && origin.length > 0 ? origin : 'Origin not recorded'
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

function EventContent({ event }: { event: InvestigationEvent }) {
  const payload = event.payload
  switch (event.event_type) {
    case 'agent_message': {
      const role = textField(payload, 'role', 'agent', 'speaker') ?? 'Agent'
      const message = textField(payload, 'message', 'content', 'text') ?? 'No message text was recorded.'
      const provenance = event.provenance
      const origin = recordingOrigin(payload)
      const knownOrigin: AgentRecordingOrigin | undefined =
        origin === 'hand-authored' || origin === 'live-recorded' ? origin : undefined
      return (
        <div className="space-y-2">
          <p className="font-semibold">{role}</p>
          <p className="whitespace-pre-wrap text-sm">{message}</p>
          <div className="flex flex-wrap items-center gap-2 text-xs">
            {provenance ? (
              <ProvenanceBadge provenance={provenance} origin={knownOrigin} />
            ) : (
              <span className="courtroom-origin">Provenance not recorded</span>
            )}
            <span className="courtroom-origin">Origin: {originLabel(payload)}</span>
          </div>
        </div>
      )
    }
    case 'status': {
      const stage = textField(payload, 'stage', 'active_stage')
      const status = textField(payload, 'status', 'state')
      const holdoutCount = countField(payload)
      return (
        <div>
          <p>{stage ? `${stageNames[stage.toLowerCase() as Stage] ?? stage}: ` : ''}{status ?? 'Status updated'}</p>
          {holdoutCount !== undefined && <p className="text-xs text-parchment-dim">Holdouts: {holdoutCount}</p>}
        </div>
      )
    }
    case 'patch':
      return (
        <p>
          Patch attempt {typeof payload.attempt_number === 'number' ? payload.attempt_number : 'not reported'}:
          {' '}{textField(payload, 'status') ?? 'status not reported'}
        </p>
      )
    case 'case_result': {
      const holdoutCount = countField(payload)
      return (
        <div className="flex flex-wrap items-center gap-3">
          <span className="font-mono">{textField(payload, 'case_id') ?? 'Case'}</span>
          <StateLabel value={payload.state} />
          {textField(payload, 'outcome_class') && <span>{textField(payload, 'outcome_class')}</span>}
          {holdoutCount !== undefined && <span className="text-xs text-parchment-dim">Holdouts: {holdoutCount}</span>}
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
  const [snapshot, setSnapshot] = useState<CourtroomSnapshot>(() => emptySnapshot(id, source))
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
    return undefined
  }, [events])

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
                <div className="mt-2"><EventContent event={event} /></div>
              </li>
            ))}
          </ol>
        )}
      </section>

      <p className="text-sm">
        <Link className="text-candle underline underline-offset-4" to={`/investigations/${id}/verdict`}>
          View the case report
        </Link>
      </p>
    </section>
  )
}
