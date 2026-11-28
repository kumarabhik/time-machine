import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import type { Incident } from '../../api/client'
import { fixtureSource } from '../../api/source'
import { App } from '../../App'
import { fixtureIncidents } from '../../fixtures/incidents'
import { formatUtc, shortSha } from '../../lib/format'

function withIncidents(items: Incident[]) {
  return { ...fixtureSource(), listIncidents: async () => items }
}

const base = fixtureIncidents[2] as Incident // zero installments, APPROXIMATE

describe('Docket (U02)', () => {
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
