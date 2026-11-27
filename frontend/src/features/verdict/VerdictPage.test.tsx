import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import { fixtureSource } from '../../api/source'

describe('verdict report screen (U10)', () => {
  it('uses plain-English copy and does not turn a fixture into a success claim', async () => {
    render(<App source={fixtureSource()} initialPath="/investigations/inv_fixture_zero_installments/verdict" />)

    expect(await screen.findByRole('heading', { name: 'Not judged yet' })).toBeInTheDocument()
    expect(screen.getByText(/fixture report only/i)).toBeInTheDocument()
    expect(screen.getByText(/no ledger entries/i)).toBeInTheDocument()
    expect(screen.getByText(/Production deployment:/i)).toHaveTextContent('not performed')
    expect(screen.getByRole('status', { name: /fixture data/i })).toHaveTextContent('FIXTURE DATA')
  })

  it('wires the Judge verdict to plain-English wording', async () => {
    const source = fixtureSource()
    const report = await source.getReport('inv_guilty')
    report.dimensions.candidate_verdict = 'GUILTY'
    report.ledger = [
      {
        id: 'E009',
        source: 'candidate_verification',
        expected: 'all required checks pass',
        observed: 'contract check failed',
        result: 'FAIL',
        created_at: '2026-11-27T00:00:00Z',
      },
    ]

    render(
      <App
        source={{ ...source, getReport: async () => report }}
        initialPath="/investigations/inv_guilty/verdict"
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Guilty' })).toBeInTheDocument()
    expect(screen.getByText(/must not ship/i)).toBeInTheDocument()
    expect(screen.getByText('contract check failed')).toBeInTheDocument()
  })
})
