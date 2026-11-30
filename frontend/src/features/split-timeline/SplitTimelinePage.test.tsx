import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import { fixtureSource, type DataSource, type ResultsBundle } from '../../api/source'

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
    expect(within(patched).getByRole('region', { name: 'Database row changes' })).toHaveTextContent('Not reported')
    expect(within(patched).getByRole('region', { name: 'Mock recorder calls' })).toHaveTextContent('Not reported')
    expect(screen.getByRole('status', { name: /fixture data/i })).toHaveTextContent('FIXTURE DATA')
  })

  it('shows an explicit empty state when no baseline or candidate runs exist', async () => {
    const source: DataSource = { ...fixtureSource(), getResults: async () => ({ runs: [] }) }
    render(<App source={source} initialPath="/investigations/empty/split-timeline" />)
    expect(await screen.findByText(/no original or patched runs are available/i)).toBeInTheDocument()
  })

  it('renders fixture, row, mock, step, and resource evidence without exposing holdout details', async () => {
    const results: ResultsBundle = {
      runs: [
        {
          id: 'run-original',
          run_type: 'BASELINE',
          status: 'COMPLETED',
          commit_sha: 'abcdef1234567890',
          fixture_digest: 'sha256:fixture-real',
          duration_ms: 987,
          steps: [{ id: 's1', status: 500, transport: 'response' }],
          db_changes: [{ table: 'payments', key: 'pay_7', kind: 'updated', columns: [
            { column: 'refunded_amount', before: 0, after: 1000 },
          ] }],
          mock_calls: { counts: { 'payment_gateway.refund': 1 }, ok: true },
          outcome: { http_status: 500, outcome_class: 'HTTP_500_RECOVERED', reproduction_status: 'MATCHED' },
          resource_usage: { host: { cpu_seconds: 2, memory_peak_bytes: 2048 } },
        },
        {
          id: 'secret-holdout-run',
          run_type: 'CANDIDATE',
          status: 'COMPLETED',
          outcome: { http_status: 422, outcome_class: 'HTTP_422' },
          executions: [{
            suite: 'holdout', case_id: 'secret-holdout-case', repeat_no: 2,
            outcome_class: 'HTTP_422', state: 'FAIL', failures: ['secret holdout input detail'],
          }],
        },
      ],
    }
    const source: DataSource = { ...fixtureSource(), getResults: async () => results }
    render(<App source={source} initialPath="/investigations/inv_api/split-timeline" />)

    await screen.findByRole('heading', { name: 'Original and patched runs' })
    const group = screen.getByRole('group', { name: 'Original and patched runs' })
    const original = within(group).getByRole('region', { name: 'Original run' })
    expect(within(original).getByText('sha256:fixture-real')).toBeInTheDocument()
    expect(within(original).getByRole('region', { name: 'Database row changes' })).toHaveTextContent('payments / updated / pay_7')
    expect(within(original).getByRole('region', { name: 'Database row changes' })).toHaveTextContent('refunded_amount: 0 to 1000')
    expect(within(original).getByText(/payment_gateway\.refund: 1/)).toBeInTheDocument()
    expect(within(original).getByText('Recorder integrity: OK')).toBeInTheDocument()
    expect(within(original).getByText(/s1.*500.*response/)).toBeInTheDocument()
    expect(within(original).getByRole('region', { name: 'Host resource usage' })).toHaveTextContent('2 seconds')
    expect(within(original).getByRole('region', { name: 'Host resource usage' })).toHaveTextContent('2048 bytes')
    expect(screen.getByText(/Holdout observations: 1 total; 0 pass; 1 fail/)).toBeInTheDocument()
    expect(screen.queryByText(/secret-holdout|secret holdout input detail/)).not.toBeInTheDocument()
    expect(screen.queryByText(/does not expose a fixture identifier/i)).not.toBeInTheDocument()
  })

})
