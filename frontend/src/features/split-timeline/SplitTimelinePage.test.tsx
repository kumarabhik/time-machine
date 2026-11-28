import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import { ApiRequestError, fixtureSource, type DataSource } from '../../api/source'

describe('split timeline (U05)', () => {
  it('compares original and patched observations and names unavailable evidence', async () => {
    render(
      <App
        source={fixtureSource()}
        initialPath="/investigations/inv_fixture_zero_installments/split-timeline"
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Original and patched runs' })).toBeInTheDocument()
    const group = screen.getByRole('group', { name: 'Original and patched runs' })
    const original = within(group).getByRole('region', { name: 'Original run' })
    const patched = within(group).getByRole('region', { name: 'Patched run' })
    expect(within(original).getByText('HTTP_500_RECOVERED')).toBeInTheDocument()
    expect(within(patched).getByText('HTTP_422')).toBeInTheDocument()
    expect(within(original).getByText('COMPLETED')).toBeInTheDocument()
    expect(within(patched).getByRole('region', { name: 'Row diff' })).toHaveTextContent(
      'Not included in the current results response.',
    )
    expect(within(patched).getByRole('region', { name: 'Mock calls' })).toHaveTextContent(
      'Not included in the current results response.',
    )
    expect(screen.getByRole('status', { name: /fixture data/i })).toHaveTextContent('FIXTURE DATA')
  })

  it('shows an explicit empty state when no baseline or candidate runs exist', async () => {
    const source: DataSource = { ...fixtureSource(), getResults: async () => ({ runs: [] }) }
    render(<App source={source} initialPath="/investigations/empty/split-timeline" />)
    expect(await screen.findByText(/no original or patched runs are available/i)).toBeInTheDocument()
  })

  it('explains that results are under construction when the backend returns 501', async () => {
    const source: DataSource = {
      ...fixtureSource(),
      getResults: async () => { throw new ApiRequestError(501, 'NOT_IMPLEMENTED', 'not implemented yet') },
    }
    render(<App source={source} initialPath="/investigations/inv-building/split-timeline" />)
    expect(await screen.findByText('Not available yet: the backend endpoint is still being built.')).toBeInTheDocument()
    expect(screen.queryByText('Could not load data')).not.toBeInTheDocument()
  })
})
