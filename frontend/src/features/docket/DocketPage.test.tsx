import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import type { Incident } from '../../api/client'
import { fixtureSource } from '../../api/source'
import { App } from '../../App'
import { fixtureIncidents } from '../../fixtures/incidents'
import { formatUtc, shortSha } from '../../lib/format'
import { ApiRequestError } from '../../api/source'

function withIncidents(items: Incident[]) {
  return { ...fixtureSource(), listIncidents: async () => items }
}

const base = fixtureIncidents[2] as Incident // zero installments, APPROXIMATE

describe('Docket (U02)', () => {
  it('shows the fixture-labeled guest replay banner and reset 501 state, then reloads incidents', async () => {
    let loads = 0
    const source = {
      ...withIncidents([base]),
      listIncidents: async () => { loads += 1; return [base] },
      getDemoStatus: async () => ({ mode: 'replay' as const, guest: true, kill_switch: false, runs_per_hour: 3, runs_left_this_hour: 2, active_runs: 0, max_active_runs: 2 }),
      resetDemoSession: async () => ({ status: 501 }),
    }
    render(<App source={source} initialPath="/" />)

    expect(await screen.findByRole('region', { name: 'Guest demo status' })).toHaveTextContent(
      'FIXTURE PREVIEW: Guest demo, REPLAY mode, answers are recorded',
    )
    expect(screen.getByRole('region', { name: 'Guest demo status' })).toHaveTextContent('2 of 3 runs left this hour')
    const initialLoads = loads
    await userEvent.click(screen.getByRole('button', { name: 'Reset demo' }))
    expect(await screen.findByRole('status', { name: '' })).toHaveTextContent('not available yet')
    await screen.findByRole('article', { name: base.error_type })
    expect(loads).toBeGreaterThan(initialLoads)
  })

  it.each([
    [429, '45', 'Rate limit reached. Retry-After: 45.'],
    [503, undefined, 'The investigation service is unavailable because the kill switch is active. Try again later.'],
  ] as const)('explains HTTP %s from the investigation action', async (status, retryAfter, message) => {
    const source = {
      ...withIncidents([base]),
      startInvestigation: async () => { throw new ApiRequestError(status, 'SERVICE_ERROR', 'request failed', undefined, retryAfter) },
    }
    render(<App source={source} initialPath="/" />)
    await userEvent.click(await screen.findByRole('button', { name: /Put on trial/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(message)
  })

  it.each([
    ['RUNS_PER_HOUR_LIMIT', 'Your session reached its hourly run limit. Wait 37 seconds before trying again.'],
    ['GLOBAL_RUNS_PER_HOUR_LIMIT', 'The demo reached its global hourly run limit. Wait 37 seconds before trying again.'],
    ['ACTIVE_RUNS_LIMIT', 'The demo is running its maximum number of cases. Wait 37 seconds before trying again.'],
    ['DEMO_PAUSED', 'The demo is paused. Try again later.'],
    ['GUEST_REPLAY_ONLY', 'Guest sessions can only run recorded replays.'],
    ['UNKNOWN_SESSION', 'Your demo session was not found. Reload the page to get a new session.'],
  ])('explains %s by code, not response message', async (code, expected) => {
    const status = code === 'DEMO_PAUSED' ? 503 : code === 'GUEST_REPLAY_ONLY' || code === 'UNKNOWN_SESSION' ? 403 : 429
    const source = {
      ...withIncidents([base]),
      startInvestigation: async () => { throw new ApiRequestError(status, code, 'untrusted message', undefined, '37') },
    }
    render(<App source={source} initialPath="/" />)
    await userEvent.click(await screen.findByRole('button', { name: /Put on trial/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(expected)
    expect(screen.getByRole('alert')).not.toHaveTextContent('untrusted message')
  })

  it('offers a watch link when another visitor already started the case', async () => {
    const source = {
      ...withIncidents([base]),
      startInvestigation: async () => { throw new ApiRequestError(409, 'ACTIVE_INVESTIGATION_EXISTS', 'unstable', 'inv_other') },
    }
    render(<App source={source} initialPath="/" />)
    await userEvent.click(await screen.findByRole('button', { name: /Put on trial/i }))
    expect(await screen.findByRole('link', { name: 'Watch the running case' })).toHaveAttribute('href', '/investigations/inv_other/courtroom')
  })

  it('explains reset conflict by code', async () => {
    const source = {
      ...withIncidents([base]),
      resetDemoSession: async () => ({ status: 409, code: 'ACTIVE_INVESTIGATION' }),
    }
    render(<App source={source} initialPath="/" />)
    await userEvent.click(await screen.findByRole('button', { name: 'Reset demo' }))
    expect(await screen.findByText('Finish or cancel your active investigation before resetting the demo session.')).toHaveAttribute('role', 'status')
  })

  it('confirms a successful 204 session reset', async () => {
    const source = {
      ...withIncidents([base]),
      resetDemoSession: async () => ({ status: 204 }),
    }
    render(<App source={source} initialPath="/" />)
    await userEvent.click(await screen.findByRole('button', { name: 'Reset demo' }))
    expect(await screen.findByText('Demo session reset. A new session is ready.')).toHaveAttribute('role', 'status')
  })

  it('renders one card per incident with error, route, commit, deployment, count and first seen', async () => {
    render(<App source={withIncidents([base])} initialPath="/" />)
    const card = await screen.findByRole('article', { name: base.error_type })
    const c = within(card)
    expect(c.getByText(/payment-service · \/api\/payments/)).toBeInTheDocument()
    expect(c.getByText(shortSha(base.commit_sha))).toBeInTheDocument()
    expect(c.getByText('deploy_102')).toBeInTheDocument()
    expect(c.getByText('12 times')).toBeInTheDocument()
    expect(c.getByText(formatUtc(base.first_seen))).toBeInTheDocument()
  })

  it('keeps long deployment IDs inside their column and exposes the full value in the title', async () => {
    const deploymentId = 'deploy_e2e_1795800812'
    render(<App source={withIncidents([{ ...base, last_seen_deployment_id: deploymentId }])} initialPath="/" />)

    const card = await screen.findByRole('article', { name: base.error_type })
    const deployment = within(card).getByText(deploymentId)
    expect(deployment).toHaveAttribute('title', deploymentId)
    expect(deployment).toHaveClass('break-all')
    expect(deployment.parentElement).toHaveClass('min-w-0')
  })

  it('shows fidelity with an icon AND a word (never color alone)', async () => {
    render(<App source={fixtureSource()} initialPath="/" />)
    expect(await screen.findAllByText('Faithful replay')).not.toHaveLength(0)
    expect(screen.getByText('Approximate replay')).toBeInTheDocument()
    expect(screen.getByText("Evidence only, can't replay")).toBeInTheDocument()
  })

  it('filters to active incidents by default and shows resolved ones under All', async () => {
    const resolved: Incident = { ...base, id: 'inc_resolved', status: 'RESOLVED', error_type: 'old resolved bug' }
    render(<App source={withIncidents([base, resolved])} initialPath="/" />)
    expect(await screen.findByRole('article', { name: base.error_type })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'old resolved bug' })).not.toBeInTheDocument()

    await userEvent.click(screen.getByLabelText('All'))
    expect(await screen.findByRole('article', { name: 'old resolved bug' })).toBeInTheDocument()
    expect(screen.getByText('Resolved')).toBeInTheDocument()
  })

  it('says when an incident reopened after resolution', async () => {
    render(<App source={withIncidents([{ ...base, status: 'REOPENED', reopen_count: 2 }])} initialPath="/" />)
    expect(await screen.findByText(/Reopened 2 times after resolution/)).toBeInTheDocument()
    expect(screen.getByText('Reopened', { selector: 'span' })).toBeInTheDocument()
  })

  it('shows an explicit empty state when nothing is active', async () => {
    render(<App source={withIncidents([{ ...base, status: 'RESOLVED' }])} initialPath="/" />)
    expect(await screen.findByText(/No active incidents/)).toBeInTheDocument()
  })
})
