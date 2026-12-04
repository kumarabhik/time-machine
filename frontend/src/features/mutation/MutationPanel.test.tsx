import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { MutationPanel } from './MutationPanel'
import type { MutationApi, MutationRun } from './mutationApi'

const base: MutationRun = {
  run_id: 'mut_1', investigation_id: 'inv_1', patch_id: 'pat_1', verdict_id: 'ver_1', max_mutants: 6, status: 'RUNNING', created_at: '2026-12-04T01:00:00Z',
}

const rate = { killed: 2, evaluated: 3, lower: 0.09, upper: 0.99, confidence: 0.95 as const, method: 'clopper-pearson' as const }

const done: MutationRun = {
  ...base,
  status: 'COMPLETED',
  baseline: 'PASSED',
  completed_at: '2026-12-04T01:08:00Z',
  mutants: [
    { id: 'M1', path: 'refund/service.go', line: 49, operator: 'NEGATE_CONDITION', original: 'err != nil', replacement: '!(err != nil)', outcome: 'KILLED', killed_by: ['protected', 'adversarial'], failed_cases: ['P1', 'PR1'] },
    { id: 'M2', path: 'refund/service.go', line: 73, operator: 'BOUNDARY', original: '<', replacement: '<=', outcome: 'KILLED', killed_by: ['adversarial'], failed_cases: ['P2'] },
    { id: 'M3', path: 'refund/service.go', line: 93, operator: 'ARITHMETIC', original: '+', replacement: '-', outcome: 'SURVIVED', killed_by: [], failed_cases: [] },
  ],
  summary: {
    mutants: 3, evaluated: 3, killed: 2, survived: 1, build_errors: 0, inconclusive: 0, not_run: 0,
    killed_without_prosecutor: 1, killed_by_prosecutor: 2, killed_only_by_prosecutor: 1, rate, rate_without_prosecutor: { ...rate, killed: 1 },
    statement: '2 of 3 evaluated mutants were failed by at least one visible case. A survivor may be an equivalent mutant.',
    assumptions: ['The sealed holdouts were not used.'],
  },
}

function api(over: Partial<MutationApi> = {}): MutationApi {
  return { list: vi.fn().mockResolvedValue([]), start: vi.fn().mockResolvedValue(base), ...over }
}

describe('mutation panel (P2-09)', () => {
  it('offers nothing on fixture data and never calls the API', () => {
    const a = api()
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="fixtures" api={a} />)
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(a.list).not.toHaveBeenCalled()
  })

  it.each(['GUILTY', 'UNPROVEN', 'MITIGATED', undefined])('is offered only for a PROVEN patch, not for %s', (verdict) => {
    const a = api()
    render(<MutationPanel investigationId="inv_1" verdict={verdict} sourceKind="live" api={a} />)
    expect(screen.getByText(/only for a PROVEN patch/i)).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(a.list).not.toHaveBeenCalled()
  })

  it('starts a run on request and shows that it is running', async () => {
    const user = userEvent.setup()
    const a = api({ list: vi.fn().mockResolvedValueOnce([]).mockResolvedValue([base]) })
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={a} pollMs={1_000_000} />)
    await user.click(await screen.findByRole('button', { name: /measure test strength/i }))
    expect(a.start).toHaveBeenCalledWith('inv_1')
    expect(await screen.findByText('RUNNING')).toBeInTheDocument()
    expect(screen.getByText(/about 90 seconds per mutant/i)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /measure test strength/i })).not.toBeInTheDocument()
  })

  it('shows the report with who killed what and never calls a survivor a weak test', async () => {
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={api({ list: vi.fn().mockResolvedValue([done]) })} />)
    expect(await screen.findByText(/2 of 3 evaluated mutants/)).toBeInTheDocument()
    expect(screen.getByText(/2 of 3 killed.*95% interval/i)).toBeInTheDocument()
    const rows = within(screen.getByRole('table', { name: /mutants/i })).getAllByRole('row')
    expect(rows).toHaveLength(4)
    expect(within(rows[1] as HTMLElement).getByText('KILLED')).toBeInTheDocument()
    expect(within(rows[1] as HTMLElement).getByText(/protected, adversarial/)).toBeInTheDocument()
    expect(within(rows[3] as HTMLElement).getByText('SURVIVED')).toBeInTheDocument()
    expect(screen.getByText('The sealed holdouts were not used.')).toBeInTheDocument()
    expect(screen.getByText(/never changes the verdict/i)).toBeInTheDocument()
    expect(screen.queryByText(/weak/i)).not.toBeInTheDocument()
  })

  it('shows a failed baseline as an alert and reports no rate', async () => {
    const failed: MutationRun = { ...done, baseline: 'FAILED', baseline_detail: 'the proven patch did not pass visible cases: P1', mutants: [], summary: { ...done.summary, killed: 0, evaluated: 0, rate: undefined, rate_without_prosecutor: undefined, statement: 'The patched code itself failed a visible case.' } as MutationRun['summary'] }
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={api({ list: vi.fn().mockResolvedValue([failed]) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/did not pass visible cases: P1/)
    expect(screen.queryByText(/95% interval/)).not.toBeInTheDocument()
  })

  it('shows a run whose job ended without a result as FAILED with its error, and allows another', async () => {
    const dead: MutationRun = { ...base, status: 'FAILED', error: 'sandbox gone' }
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={api({ list: vi.fn().mockResolvedValue([dead]) })} />)
    expect(await screen.findByText('FAILED')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent(/sandbox gone/)
    expect(screen.getByRole('button', { name: /measure test strength/i })).toBeInTheDocument()
  })

  it('polls while a run is running and shows the report when it completes', async () => {
    const list = vi.fn().mockResolvedValueOnce([base]).mockResolvedValue([done])
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={api({ list })} pollMs={20} />)
    expect(await screen.findByText(/2 of 3 evaluated mutants/)).toBeInTheDocument()
    expect(list.mock.calls.length).toBeGreaterThanOrEqual(2)
  })

  it('explains a refusal and treats an unreadable list as an error', async () => {
    const user = userEvent.setup()
    const denied = api({ start: vi.fn().mockRejectedValue(new Error('HTTP 403 (FORBIDDEN: no)')) })
    const { unmount } = render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={denied} />)
    await user.click(await screen.findByRole('button', { name: /measure test strength/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/needs start_investigation/i)
    unmount()
    render(<MutationPanel investigationId="inv_1" verdict="PROVEN" sourceKind="live" api={api({ list: vi.fn().mockRejectedValue(new Error('HTTP 500 (INTERNAL: boom)')) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/could not be read.*500/i)
  })
})
