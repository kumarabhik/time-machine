import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import { ApiRequestError, fixtureSource } from '../../api/source'

describe('counterfactual screen (U07)', () => {
  it('compares three observed timelines and keeps the fixture label visible', async () => {
    render(<App source={fixtureSource()} initialPath="/investigations/inv_fixture_zero_installments/counterfactual" />)

    expect(await screen.findByRole('heading', { name: 'One scenario, three timelines' })).toBeInTheDocument()
    const group = screen.getByRole('group', { name: 'Counterfactual timelines' })
    expect(within(group).getByRole('heading', { name: 'Previous commit' })).toBeInTheDocument()
    expect(within(group).getByRole('heading', { name: 'Failing commit' })).toBeInTheDocument()
    expect(within(group).getByRole('heading', { name: 'Candidate patch' })).toBeInTheDocument()
    expect(within(group).getByText(/HTTP_500_RECOVERED/)).toBeInTheDocument()
    expect(screen.getByText(/does not expose a per-run fixture digest/i)).toBeInTheDocument()
    expect(screen.getByRole('status', { name: /fixture data/i })).toHaveTextContent('FIXTURE DATA')
  })

  it('shows explicit missing results rather than inventing a timeline', async () => {
    render(
      <App
        source={{ ...fixtureSource(), getResults: async () => ({ runs: [] }) }}
        initialPath="/investigations/inv_empty/counterfactual"
      />,
    )

    expect(await screen.findByText(/no timeline runs are available/i)).toBeInTheDocument()
  })

  it('explains that results are under construction when the backend returns 501', async () => {
    const source = {
      ...fixtureSource(),
      getResults: async () => { throw new ApiRequestError(501, 'NOT_IMPLEMENTED', 'not implemented yet') },
    }
    render(<App source={source} initialPath="/investigations/inv-building/counterfactual" />)

    expect(await screen.findByText('Not available yet: the backend endpoint is still being built.')).toBeInTheDocument()
    expect(screen.queryByText('Could not load data')).not.toBeInTheDocument()
  })
})
