import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import type { FeasibilityReport } from '../../api/client'
import { createApiClient } from '../../api/client'
import { ApiRequestError, type DataSource, fixtureSource, liveSource } from '../../api/source'
import { App } from '../../App'
import { fixtureFeasibility, fixtureInvestigation } from '../../fixtures/investigation'

const path = `/investigations/${fixtureInvestigation.id}/feasibility`

describe('Feasibility (U09)', () => {
  it('lists every input with its status as an icon and a word, and the fidelity', async () => {
    render(<App source={fixtureSource()} initialPath={path} />)
    expect(await screen.findByRole('heading', { name: 'What was captured' })).toBeInTheDocument()
    expect(screen.getByText('Approximate replay')).toBeInTheDocument()
    expect(screen.getByText(fixtureFeasibility.message)).toBeInTheDocument()
    const row = screen.getByRole('row', { name: /payment_gateway_responses/ })
    expect(within(row).getByText(/Missing/)).toBeInTheDocument()
    expect(within(row).getByText('On the failing path')).toBeInTheDocument()
    expect(within(screen.getByRole('row', { name: /db_pre_state/ })).getByText(/Synthetic/)).toBeInTheDocument()
  })

  it('approving an approximate replay calls the API once and says what happens next', async () => {
    const source = fixtureSource()
    const spy = vi.spyOn(source, 'proceedApproximate')
    render(<App source={source} initialPath={path} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Proceed with approximate replay' }))
    expect(await screen.findByText(/Approved\. The replay plan is being rebuilt \(BUILDING_MANIFEST\)/)).toBeInTheDocument()
    expect(spy).toHaveBeenCalledTimes(1)
    expect(spy).toHaveBeenCalledWith(fixtureInvestigation.id)
    expect(screen.queryByRole('button', { name: 'Proceed with approximate replay' })).not.toBeInTheDocument()
  })

  it('explains cross-session context refusal from the code, not the API message', async () => {
    const source = {
      ...fixtureSource(),
      proceedApproximate: async () => { throw new ApiRequestError(403, 'NOT_YOUR_INVESTIGATION', 'unstable server message') },
    }
    render(<App source={source} initialPath={path} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Proceed with approximate replay' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('This investigation belongs to another session. You cannot add context to it.')
    expect(screen.getByRole('alert')).not.toHaveTextContent('unstable server message')
  })

  it('offers no approval for a forensic case and says why', async () => {
    const forensic: FeasibilityReport = { ...fixtureFeasibility, fidelity: 'FORENSIC', can_replay: false, requires_confirmation: false }
    const source: DataSource = { ...fixtureSource(), getFeasibility: async () => forensic }
    render(<App source={source} initialPath={path} />)
    expect(await screen.findByText(/Evidence only: this incident can't be replayed/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Proceed/ })).not.toBeInTheDocument()
  })

  it('shows the error when the feasibility report is not available yet', async () => {
    const source: DataSource = {
      ...fixtureSource(),
      getFeasibility: async () => {
        throw new Error('no manifest has been built for this investigation yet')
      },
    }
    render(<App source={source} initialPath={path} />)
    expect(await screen.findByText(/no manifest has been built/)).toBeInTheDocument()
  })
})

describe('Put on trial (Docket → feasibility)', () => {
  it('starts an investigation and opens its feasibility screen', async () => {
    render(<App source={fixtureSource()} initialPath="/" />)
    const [first] = await screen.findAllByRole('button', { name: '⚖ Put on trial' })
    if (!first) throw new Error('no Put on trial button')
    await userEvent.click(first)
    expect(await screen.findByRole('heading', { name: 'What was captured' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Open the courtroom' })).toHaveAttribute(
      'href', `/investigations/${fixtureInvestigation.id}/courtroom`,
    )
  })

  it('preserves an active investigation conflict and its watchable id (409)', async () => {
    const fetchImpl = vi.fn(async (req: Request) => {
      expect(req.headers.get('Idempotency-Key')).toMatch(/^ui-inc_1-/)
      return new Response(
        JSON.stringify({ code: 'ACTIVE_INVESTIGATION_EXISTS', message: 'x', request_id: 'r', existing_investigation_id: 'inv_existing' }),
        { status: 409, headers: { 'Content-Type': 'application/json' } },
      )
    })
    const source = liveSource(createApiClient('t', fetchImpl as unknown as typeof fetch, 'http://api.test/api/v1'))
    await expect(source.startInvestigation('inc_1')).rejects.toMatchObject({
      status: 409,
      code: 'ACTIVE_INVESTIGATION_EXISTS',
      existingInvestigationId: 'inv_existing',
    })
  })
})
