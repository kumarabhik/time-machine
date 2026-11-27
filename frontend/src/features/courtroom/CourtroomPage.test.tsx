import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { DataSource, EventStreamListener, InvestigationEvent } from '../../api/source'
import { fixtureSource } from '../../api/source'
import { App } from '../../App'

function testEvent(
  sequence: number,
  event_type: InvestigationEvent['event_type'],
  payload: Record<string, unknown>,
  provenance?: InvestigationEvent['provenance'],
): InvestigationEvent {
  return {
    sequence,
    event_type,
    payload,
    ...(provenance ? { provenance } : {}),
    created_at: '2026-11-28T10:00:00Z',
  }
}

function sourceWithWatch(watch: (id: string, listener: EventStreamListener) => () => void): DataSource {
  return { ...fixtureSource(), watchInvestigationEvents: watch }
}

describe('Courtroom U04', () => {
  it('shows a loading state while the event feed connects', () => {
    const source = sourceWithWatch(() => () => undefined)
    render(<App source={source} initialPath="/investigations/inv-1/courtroom" />)
    expect(screen.getByText('Connecting to trial events.')).toBeInTheDocument()
    expect(screen.getByText(/Loading trial events/)).toBeInTheDocument()
  })

  it('shows an explicit empty state when the stream has no events', async () => {
    const source = sourceWithWatch((_id, listener) => {
      listener.onState('connected')
      return () => undefined
    })
    render(<App source={source} initialPath="/investigations/inv-empty/courtroom" />)
    expect(await screen.findByText('No trial events have been recorded.')).toBeInTheDocument()
  })

  it('shows an event feed error without hiding the courtroom seats', async () => {
    const source = sourceWithWatch((_id, listener) => {
      listener.onState('error', new Error('API unavailable'))
      return () => undefined
    })
    render(<App source={source} initialPath="/investigations/inv-error/courtroom" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('API unavailable')
    expect(screen.getByRole('heading', { name: 'Court seats' })).toBeInTheDocument()
    expect(screen.getByText('Detective')).toBeInTheDocument()
    expect(screen.getByText('Defense')).toBeInTheDocument()
    expect(screen.getByText('Prosecutor')).toBeInTheDocument()
    expect(screen.getByText('Judge')).toBeInTheDocument()
  })

  it('shows reconnection, provenance, scripted origin, and only holdout counts', async () => {
    const source = sourceWithWatch((_id, listener) => {
      listener.onState('reconnecting', new Error('stream closed'))
      listener.onEvent(
        testEvent(
          2,
          'agent_message',
          {
            role: 'detective',
            message: 'The baseline evidence supports this hypothesis.',
            recording: { origin: 'hand-authored' },
          },
          'REPLAY',
        ),
      )
      listener.onEvent(
        testEvent(1, 'status', {
          stage: 'detective',
          status: 'active',
          holdout_count: 7,
          holdout_inputs: ['private input must not render'],
        }),
      )
      return () => undefined
    })
    render(<App source={source} initialPath="/investigations/inv-live/courtroom" />)
    expect(await screen.findByText('Reconnecting to trial events.')).toBeInTheDocument()
    expect(screen.getByText('The baseline evidence supports this hypothesis.')).toBeInTheDocument()
    expect(screen.getByText('Origin: SCRIPTED')).toBeInTheDocument()
    expect(screen.getByLabelText(/Agent output provenance: REPLAY/)).toBeInTheDocument()
    expect(screen.getByText('Holdouts: 7')).toBeInTheDocument()
    expect(screen.queryByText('private input must not render')).not.toBeInTheDocument()
    expect(screen.getByRole('listitem', { name: /Detective Active stage/ })).toHaveAttribute('aria-current', 'step')
  })

  it('labels fixture events as scripted rather than live', async () => {
    render(<App source={fixtureSource()} initialPath="/investigations/inv-fixture/courtroom" />)
    expect(await screen.findByText(/SCRIPTED FIXTURE FEED/)).toBeInTheDocument()
    expect(await screen.findAllByText('Origin: SCRIPTED')).toHaveLength(2)
  })
})
