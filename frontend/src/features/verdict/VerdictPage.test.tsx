import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { App } from '../../App'
import { fixtureSource } from '../../api/source'

describe('verdict report screen (U10)', () => {
  it('does not link to a certificate when the API issued none', async () => {
    const source = fixtureSource()
    const report = await source.getReport('inv_not_evaluated')
    report.dimensions.candidate_verdict = 'NOT_EVALUATED'
    report.certificate = undefined

    render(
      <App
        source={{ ...source, getReport: async () => report }}
        initialPath="/investigations/inv_not_evaluated/verdict"
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Not judged yet' })).toBeInTheDocument()
    expect(screen.getByText('No certificate was issued for this investigation.')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /certificate\.pdf/i })).not.toBeInTheDocument()
  })

  it('explains an UNPROVEN result from an adversarial suite error in the report', async () => {
    const source = fixtureSource()
    const report = await source.getReport('inv_unproven')
    report.dimensions.candidate_verdict = 'UNPROVEN'
    report.certificate = { verdict: 'UNPROVEN', contract_checks: { adversarial_suite: 'ERROR' } }
    render(
      <App
        source={{ ...source, getReport: async () => report }}
        initialPath="/investigations/inv_unproven/verdict"
      />,
    )

    expect(await screen.findByRole('region', { name: 'Why this verdict' })).toHaveTextContent(
      'Adversarial cases could not run, so the Judge failed closed with an error.',
    )
  })

  it('uses plain-English copy and does not turn a fixture into a success claim', async () => {
    render(<App source={fixtureSource()} initialPath="/investigations/inv_fixture_zero_installments/verdict" />)

    expect(await screen.findByRole('heading', { name: 'Not judged yet' })).toBeInTheDocument()
    expect(screen.getByText(/fixture report only/i)).toBeInTheDocument()
    expect(screen.getByText(/no evidence ledger checks/i)).toBeInTheDocument()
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
    expect(screen.getAllByText('contract check failed').length).toBeGreaterThan(0)
  })

  it('shows certificate checks, rejected cases, warnings, hashes and the PDF link', async () => {
    const source = fixtureSource()
    const report = await source.getReport('inv_guilty')
    report.dimensions.candidate_verdict = 'GUILTY'
    report.production_deployment = 'not performed'
    report.limitations = ['Synthetic fixture used for historical database state.']
    report.certificate = {
      verdict: 'GUILTY',
      forbidden_edits: ['contracts/business/payments.yaml'],
      hashes: { manifest: 'sha256:manifest', contract: 'sha256:contract' },
      contract_checks: { business_contract: 'FAIL', protected_suite: 'PASS' },
      repeat_policy: {
        repeats: 3,
        detects_failure_rate_at_least: 0.632,
        confidence: 0.95,
        independence_assumed: true,
        case_order: 'rotated per repeat',
        shuffle_seed: '18446744073709551615',
        statement: 'Three repeats can detect a failure rate of at least 63.2%.',
      },
    }
    const trial = {
      investigation_id: 'inv_guilty',
      attempts: [{
        attempt_number: 1,
        patch_id: 'patch-1',
        verdict: {
          literal_warnings: ['hardcoded status'],
          checks: {
            business_contract: {
              state: 'FAIL',
              detail: 'status 422 is not allowed by already_fully_refunded; expected 409',
            },
          },
          feedback_for_defense: [
            'R0: status 422 is not allowed by rule already_fully_refunded (allowed [409])',
            'holdout failed',
          ],
        },
      }],
      prosecutor_cases: [
        { case_id: 'P004', status: 'rejected' as const, reject_reason: 'Case did not satisfy contract rule C-2.' },
      ],
    }

    render(
      <App
        source={{ ...source, getReport: async () => report, getTrial: async () => trial }}
        initialPath="/investigations/inv_guilty/verdict"
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Guilty' })).toBeInTheDocument()
    const whyVerdict = await screen.findByRole('region', { name: 'Why this verdict' })
    expect(whyVerdict).toHaveTextContent(
      'R0: status 422 is not allowed by rule already_fully_refunded (allowed [409])',
    )
    expect(whyVerdict).toHaveTextContent('Reported limitation: Synthetic fixture used for historical database state.')
    expect(whyVerdict.textContent?.indexOf('R0:')).toBeLessThan(
      whyVerdict.textContent?.indexOf('Reported limitation:') ?? Number.POSITIVE_INFINITY,
    )
    expect(screen.getByText('business_contract')).toBeInTheDocument()
    expect(screen.getByText('status 422 is not allowed by already_fully_refunded; expected 409')).toBeInTheDocument()
    expect(screen.getAllByText(/status 422 is not allowed by rule already_fully_refunded \(allowed \[409\]\)/)).toHaveLength(2)
    expect(screen.queryByText('holdout failed')).not.toBeInTheDocument()
    expect(screen.getByText('FAIL')).toBeInTheDocument()
    expect(screen.getByText('P004')).toBeInTheDocument()
    expect(screen.getByText('Case did not satisfy contract rule C-2.')).toBeInTheDocument()
    expect(screen.getByText('contracts/business/payments.yaml')).toBeInTheDocument()
    expect(screen.getByText('hardcoded status')).toBeInTheDocument()
    expect(screen.getByText('sha256:manifest')).toBeInTheDocument()
    expect(screen.getByText('Three repeats can detect a failure rate of at least 63.2%.')).toBeInTheDocument()
    expect(screen.getByText('Shuffle seed: 18446744073709551615')).toBeInTheDocument()
    expect(screen.getByText(/Production deployment:/i)).toHaveTextContent('not performed')
    expect(screen.getByRole('link', { name: /certificate\.pdf/i })).toHaveAttribute(
      'href',
      '/api/v1/investigations/inv_guilty/certificate.pdf',
    )

    await userEvent.click(screen.getByText('Evidence dimensions'))
    const details = screen.getByText('Evidence dimensions').closest('details')
    expect(details).not.toBeNull()
    expect(within(details as HTMLElement).getAllByRole('term')).toHaveLength(7)
  })

  it('keeps each evidence ledger column header distinct and padded', async () => {
    const source = fixtureSource()
    const report = await source.getReport('inv_fixture_zero_installments')
    report.ledger = [{
      id: 'E001',
      source: 'replay_observation',
      expected: 'HTTP 500 reproduces',
      observed: 'HTTP 500 observed',
      result: 'PASS',
      created_at: '2026-11-28T00:00:00Z',
    }]
    render(
      <App
        source={{ ...source, getReport: async () => report }}
        initialPath="/investigations/inv_fixture_zero_installments/verdict"
      />,
    )

    const table = await screen.findByRole('table', { name: 'Expected and observed evidence for every ledger check' })
    const headers = within(table).getAllByRole('columnheader')
    expect(headers.map((header) => header.textContent)).toEqual(['Evidence', 'Source', 'Result', 'Expected', 'Observed'])
    expect(headers).toHaveLength(5)
    for (const header of headers) {
      expect(header).toHaveClass('px-3', 'py-2', 'whitespace-nowrap')
    }
  })

  it('keeps the report visible when trial cases are unavailable', async () => {
    const source = fixtureSource()
    render(
      <App
        source={{ ...source, getTrial: async () => Promise.reject(new Error('trial endpoint unavailable')) }}
        initialPath="/investigations/inv_fixture_zero_installments/verdict"
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Not judged yet' })).toBeInTheDocument()
    expect(await screen.findByText(/rejected cases are unavailable: trial endpoint unavailable/i)).toBeInTheDocument()
  })

})
