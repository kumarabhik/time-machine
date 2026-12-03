import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { JuryPanel } from './JuryPanel'
import type { JuryAction, JuryApi, JuryRecord } from './juryApi'

const judge = { verdict_id: 'vrd_2', verdict: 'PROVEN' as const, attempt_number: 2, issued_at: '2026-12-03T10:00:00Z' }

const reject: JuryAction = {
  jury_action_id: 'jur_1',
  investigation_id: 'inv_1',
  verdict_id: 'vrd_2',
  judge_verdict: 'PROVEN',
  action: 'REJECT',
  reason: 'retries still double-credit',
  overrides_judge: true,
  actor_id: 'usr_dev',
  ledger_entry: 'E021',
  audit_event_id: 'aud_1',
  occurred_at: '2026-12-03T10:05:00Z',
}

const empty: JuryRecord = { investigation_id: 'inv_1', judge, human_decision: 'PENDING', actions: [] }
const decided: JuryRecord = { ...empty, human_decision: 'REJECTED', actions: [reject] }

function api(over: Partial<JuryApi> = {}): JuryApi {
  return { get: vi.fn().mockResolvedValue(empty), record: vi.fn().mockResolvedValue(reject), ...over }
}

describe('jury panel (P2-05)', () => {
  it('offers no action on fixture data', () => {
    const a = api()
    render(<JuryPanel investigationId="inv_1" sourceKind="fixtures" checks={[]} api={a} />)
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(a.get).not.toHaveBeenCalled()
  })

  it("shows the Judge's verdict unchanged beside the human decision and every action", async () => {
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={api({ get: vi.fn().mockResolvedValue(decided) })} />)
    const judgeLine = await screen.findByText(/Judge's verdict/)
    expect(judgeLine).toHaveTextContent('PROVEN')
    expect(judgeLine).toHaveTextContent('attempt 2')
    expect(screen.getByText(/Human decision/)).toHaveTextContent('REJECTED')
    const item = screen.getByRole('listitem')
    expect(item).toHaveTextContent('OVERRIDE')
    expect(item).toHaveTextContent('usr_dev')
    expect(item).toHaveTextContent('retries still double-credit')
    expect(item).toHaveTextContent('E021')
  })

  it('records a decision with its reason and check, then reloads', async () => {
    const get = vi.fn().mockResolvedValueOnce(empty).mockResolvedValue(decided)
    const record = vi.fn().mockResolvedValue(reject)
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={['holdout_suite', 'business_contract']} api={api({ get, record })} />)
    await userEvent.selectOptions(await screen.findByLabelText('Decision'), 'REJECT')
    await userEvent.selectOptions(screen.getByLabelText(/Check/), 'holdout_suite')
    await userEvent.type(screen.getByLabelText(/Reason/), '  retries still double-credit ')
    await userEvent.click(screen.getByRole('button', { name: 'Record' }))
    expect(record).toHaveBeenCalledWith('inv_1', { action: 'REJECT', reason: 'retries still double-credit', check: 'holdout_suite' })
    expect(await screen.findByRole('listitem')).toHaveTextContent('OVERRIDE')
  })

  it('warns before an override, and says the verdict will not change', async () => {
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={api()} />)
    await userEvent.selectOptions(await screen.findByLabelText('Decision'), 'REJECT')
    expect(screen.getByRole('note')).toHaveTextContent(/overrides the Judge's PROVEN/)
    expect(screen.getByRole('note')).toHaveTextContent(/verdict and certificate do not change/)
    await userEvent.selectOptions(screen.getByLabelText('Decision'), 'ACCEPT')
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
  })

  it('needs a reason that is not only spaces', async () => {
    const a = api()
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={a} />)
    const button = await screen.findByRole('button', { name: 'Record' })
    expect(button).toBeDisabled()
    await userEvent.type(screen.getByLabelText(/Reason/), '   ')
    expect(button).toBeDisabled()
    expect(a.record).not.toHaveBeenCalled()
  })

  it('shows a refusal, naming the permission', async () => {
    const a = api({ record: vi.fn().mockRejectedValue(new Error('HTTP 403 (FORBIDDEN: forbidden)')) })
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={a} />)
    await userEvent.type(await screen.findByLabelText(/Reason/), 'x')
    await userEvent.click(screen.getByRole('button', { name: 'Record' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('HTTP 403')
    expect(alert).toHaveTextContent('review_patch')
  })

  it('offers no decision before the Judge has issued a verdict', async () => {
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={api({ get: vi.fn().mockResolvedValue({ ...empty, judge: undefined }) })} />)
    expect(await screen.findByText(/no verdict to review/i)).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('shows a load failure', async () => {
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={api({ get: vi.fn().mockRejectedValue(new Error('HTTP 500')) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('HTTP 500')
  })

  it('lists a comment without an override badge', async () => {
    const comment: JuryAction = { ...reject, jury_action_id: 'jur_2', action: 'COMMENT', overrides_judge: false, check: 'holdout_suite', reason: 'case 3 is thin' }
    render(<JuryPanel investigationId="inv_1" sourceKind="live" checks={[]} api={api({ get: vi.fn().mockResolvedValue({ ...empty, actions: [comment] }) })} />)
    const item = await screen.findByRole('listitem')
    expect(within(item).queryByText('OVERRIDE')).not.toBeInTheDocument()
    expect(item).toHaveTextContent('holdout_suite')
  })
})
