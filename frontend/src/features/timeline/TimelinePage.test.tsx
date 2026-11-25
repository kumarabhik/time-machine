import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { TimelineItem } from '../../api/client'
import { fixtureSource } from '../../api/source'
import { App } from '../../App'
import { fixtureTimeline } from '../../fixtures/timeline'
import { chronological, stateAt, trackPosition } from './rewind'

const ordered = chronological(fixtureTimeline.items)

describe('rewind logic', () => {
  it('orders oldest first', () => {
    const times = ordered.map((i) => Date.parse(i.occurred_at))
    expect([...times].sort((a, b) => a - b)).toEqual(times)
    expect(ordered[0]?.kind).toBe('commit')
  })

  it('reports what was running right after each event', () => {
    // index 1 = deploy_102 at 11:30, before the first failure
    const afterDeploy = stateAt(ordered, 1)
    expect(afterDeploy?.runningDeployment?.deployment_id).toBe('deploy_102')
    expect(afterDeploy?.failuresSoFar).toBe(0)
    // index 2 = first failure on deploy_102
    expect(stateAt(ordered, 2)?.failuresSoFar).toBe(1)
    // the end: deploy_104 running, three failures
    const end = stateAt(ordered, ordered.length - 1)
    expect(end?.runningDeployment?.deployment_id).toBe('deploy_104')
    expect(end?.latestCommit?.commit_sha?.slice(0, 7)).toBe('6416d3f')
    expect(end?.failuresSoFar).toBe(3)
  })

  it('clamps out-of-range indexes and handles an empty timeline', () => {
    expect(stateAt(ordered, 999)?.at.id).toBe(ordered[ordered.length - 1]?.id)
    expect(stateAt(ordered, -5)?.at.id).toBe(ordered[0]?.id)
    expect(stateAt([], 0)).toBeNull()
  })

  it('places markers by time and spaces equal timestamps evenly', () => {
    expect(trackPosition(ordered, 0)).toBe(0)
    expect(trackPosition(ordered, ordered.length - 1)).toBe(1)
    const same: TimelineItem[] = ['a', 'b', 'c'].map((id) => ({ id, kind: 'commit', occurred_at: '2026-01-01T00:00:00Z', title: id }))
    expect([0, 1, 2].map((i) => trackPosition(same, i))).toEqual([0, 0.5, 1])
  })
})

describe('Timeline scrubber (U03)', () => {
  it('starts at the latest event and rewinds with the slider', async () => {
    render(<App source={fixtureSource()} initialPath="/timeline" />)
    const slider = await screen.findByRole('slider', { name: 'Rewind to event' })
    const panel = screen.getByLabelText('State at the selected moment')
    expect(within(panel).getByText(/deploy_104/)).toBeInTheDocument()
    expect(within(panel).getByText('3')).toBeInTheDocument()

    fireEvent.change(slider, { target: { value: '1' } }) // right after deploy_102
    expect(within(panel).getByText(/deploy_102 \(f7f87e9\)/)).toBeInTheDocument()
    expect(within(panel).getByText('0')).toBeInTheDocument()
    expect(slider).toHaveAttribute('aria-valuetext', expect.stringContaining('Deploy'))

    // Events after the selected moment are marked for screen readers too.
    expect(screen.getAllByText('(after the selected moment)').length).toBe(ordered.length - 2)
  })

  it('marks the selected event as the current step', async () => {
    render(<App source={fixtureSource()} initialPath="/timeline" />)
    const slider = await screen.findByRole('slider', { name: 'Rewind to event' })
    fireEvent.change(slider, { target: { value: '0' } })
    const current = screen.getByRole('listitem', { current: 'step' })
    expect(current).toHaveTextContent('support deferred plans with zero installments')
  })
})
