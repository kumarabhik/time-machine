import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import type { ResultsBundle } from '../../api/source'
import { fixtureSource } from '../../api/source'

describe('counterfactual screen (U07)', () => {
  it('compares three observed timelines and keeps the fixture label visible', async () => {
    render(<App source={fixtureSource()} initialPath="/investigations/inv_fixture_zero_installments/counterfactual" />)

    expect(await screen.findByRole('heading', { name: 'One scenario, three timelines' })).toBeInTheDocument()
    const group = screen.getByRole('group', { name: 'Counterfactual timelines' })
    expect(within(group).getByRole('heading', { name: 'Previous commit' })).toBeInTheDocument()
    expect(within(group).getByRole('heading', { name: 'Failing commit' })).toBeInTheDocument()
    expect(within(group).getByRole('heading', { name: 'Candidate patch' })).toBeInTheDocument()
    expect(within(group).getByText(/HTTP_500_RECOVERED/)).toBeInTheDocument()
    expect(screen.getByText(/missing digests are marked as not reported/i)).toBeInTheDocument()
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

  it('shows API run evidence and only aggregate holdout counts', async () => {
    const results: ResultsBundle = {
      runs: [
        {
          id: 'run-visible',
          run_type: 'BASELINE',
          status: 'COMPLETED',
          commit_sha: 'abcdef1234567890',
          actual_image_digest: 'sha256:image-visible',
          patch_id: 'patch-visible',
          fixture_digest: 'sha256:fixture-visible',
          duration_ms: 1234,
          steps: [{ id: 's1', status: 500, transport: 'response' }],
          db_changes: [{ table: 'payments', key: 'pay_1', kind: 'inserted' }],
          mock_calls: { counts: { 'payment_gateway.charge': 1 }, ok: true },
          outcome: {
            http_status: 500,
            outcome_class: 'HTTP_500_RECOVERED',
            reproduction_status: 'MATCHED',
            signature_diff: ['frame changed'],
          },
          executions: [{
            suite: 'adversarial', case_id: 'P1', repeat_no: 1,
            outcome_class: 'HTTP_500_RECOVERED', state: 'PASS', failures: [],
          }],
          resource_usage: { host: { cpu_seconds: 1.25, memory_peak_bytes: 1024, pids_peak: 3, oom_killed: false } },
        },
        {
          id: 'secret-holdout-run',
          run_type: 'BASELINE',
          status: 'COMPLETED',
          outcome: { http_status: 422, outcome_class: 'HTTP_422' },
          executions: [{
            suite: 'holdout', case_id: 'secret-holdout-case', repeat_no: 1,
            outcome_class: 'HTTP_422', state: 'FAIL', failures: ['secret holdout reason'],
          }],
        },
      ],
    }
    const source = { ...fixtureSource(), getResults: async () => results }
    render(<App source={source} initialPath="/investigations/inv_api/counterfactual" />)

    await screen.findByRole('heading', { name: 'One scenario, three timelines' })
    const group = screen.getByRole('group', { name: 'Counterfactual timelines' })
    const baseline = within(group).getByRole('region', { name: 'Failing commit' })
    expect(within(baseline).getByText('Run ID')).toBeInTheDocument()
    expect(within(baseline).getByText('abcdef1')).toBeInTheDocument()
    expect(within(baseline).getByText('sha256:fixture-visible')).toBeInTheDocument()
    expect(within(baseline).getByText('1,234 ms')).toBeInTheDocument()
    expect(within(baseline).getByText(/s1.*500.*response/)).toBeInTheDocument()
    expect(within(baseline).getByText(/payments.*inserted.*pay_1/)).toBeInTheDocument()
    expect(within(baseline).getByText(/payment_gateway\.charge: 1/)).toBeInTheDocument()
    expect(within(baseline).getByText('Recorder integrity: OK')).toBeInTheDocument()
    expect(within(baseline).getByRole('region', { name: 'Host resource usage' })).toHaveTextContent('1.25 seconds')
    expect(within(baseline).getByRole('region', { name: 'Host resource usage' })).toHaveTextContent('1024 bytes')
    expect(within(baseline).getByRole('region', { name: 'Host resource usage' })).toHaveTextContent('3 processes')
    expect(screen.getByText(/Holdout observations: 1 total; 0 pass; 1 fail/)).toBeInTheDocument()
    expect(screen.queryByText(/secret-holdout|secret holdout reason/)).not.toBeInTheDocument()
    expect(screen.getByText(/missing digests are marked as not reported/i)).toBeInTheDocument()
  })

})
