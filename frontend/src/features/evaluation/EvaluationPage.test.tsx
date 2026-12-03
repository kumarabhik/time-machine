import { render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { EvaluationView } from './EvaluationPage'
import type { EvaluationApi, EvaluationSummary } from './evaluationApi'

const summary: EvaluationSummary = {
  project_id: 'prj_demo',
  generated_at: '2026-12-04T09:00:00Z',
  investigations: 8,
  rates: [
    { metric: 'reproduction_rate', mode: 'all', k: 5, n: 7, rate: 0.714, ci_low: 0.29, ci_high: 0.963, statement: '5 of 7 (71%, 95% CI 29.0% to 96.3%)' },
    { metric: 'repair_success_rate', mode: 'replay', k: 2, n: 3, rate: 0.667, ci_low: 0.094, ci_high: 0.992, statement: '2 of 3 (67%, 95% CI 9.4% to 99.2%)' },
    { metric: 'repair_success_rate', mode: 'live', k: 0, n: 0, statement: 'no data (0 of 0)' },
  ],
  distributions: [
    { metric: 'investigation_duration', mode: 'replay', unit: 'seconds', n: 5, median: 300, min: 120, max: 500, statement: 'n = 5, median 300.0 s, min 120.0 s, max 500.0 s' },
    { metric: 'provider_requests_per_investigation', mode: 'live', unit: 'requests', n: 0, statement: 'no data (n = 0)' },
  ],
  not_measured: [{ metric: 'false_validation_rate', reason: 'needs patches labelled incorrect by hand' }],
  caveats: ['Every stored investigation of the project counts, demo runs included.'],
}

function api(over: Partial<EvaluationApi> = {}): EvaluationApi {
  return { get: vi.fn().mockResolvedValue(summary), ...over }
}

describe('evaluation dashboard (P2-19)', () => {
  it('offers nothing on fixture data and calls no API', () => {
    const a = api()
    render(<EvaluationView sourceKind="fixtures" projectId="prj_demo" api={a} />)
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(a.get).not.toHaveBeenCalled()
  })

  it('shows every rate as its statement, with the mode, never pooled', async () => {
    render(<EvaluationView sourceKind="live" projectId="prj_demo" api={api()} />)
    const rates = await screen.findByRole('table', { name: 'Rates' })
    const rows = within(rates).getAllByRole('row')
    expect(rows).toHaveLength(4)
    expect(rows[1]).toHaveTextContent('Reproduction rate')
    expect(rows[1]).toHaveTextContent('5 of 7 (71%, 95% CI 29.0% to 96.3%)')
    expect(rows[2]).toHaveTextContent('replay')
    expect(rows[3]).toHaveTextContent('live')
    expect(rows[3]).toHaveTextContent('no data (0 of 0)')
  })

  it('shows durations and requests, and says what is not measured and why', async () => {
    render(<EvaluationView sourceKind="live" projectId="prj_demo" api={api()} />)
    const dists = await screen.findByRole('table', { name: 'Durations and requests' })
    expect(dists).toHaveTextContent('n = 5, median 300.0 s, min 120.0 s, max 500.0 s')
    expect(dists).toHaveTextContent('no data (n = 0)')
    const gaps = screen.getByRole('list', { name: 'Not measured' })
    expect(gaps).toHaveTextContent('False validation rate')
    expect(gaps).toHaveTextContent('needs patches labelled incorrect by hand')
    expect(screen.getByText(/demo runs included/)).toBeInTheDocument()
    expect(screen.getByText(/8 investigations/)).toBeInTheDocument()
  })

  it('shows a load failure', async () => {
    render(<EvaluationView sourceKind="live" projectId="prj_demo" api={api({ get: vi.fn().mockRejectedValue(new Error('HTTP 500')) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('HTTP 500')
  })

  it('reads the project it is given', async () => {
    const a = api()
    render(<EvaluationView sourceKind="live" projectId="prj_x" api={a} />)
    await screen.findByRole('table', { name: 'Rates' })
    expect(a.get).toHaveBeenCalledWith('prj_x')
  })
})
