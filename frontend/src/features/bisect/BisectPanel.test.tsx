import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { BisectPanel } from './BisectPanel'
import type { Bisect, BisectApi } from './bisectApi'

const c0 = '08aef5cc0c7220df95e10a6ae545a56c65da8fc1'
const c1 = 'f7f87e9402521c19d7f340bf946f9e32b740cef5'
const c2 = '13503ddd5ed2a448ec495779557c4db7c620e62f'
const c3 = '6416d3f25e8f6c89fac9017f9b581ab0bf072a81'
const hash = 'sha256:' + 'a'.repeat(64)

const run = { outcome_class: 'HTTP_422', reproduction_status: 'MISMATCHED' as const, signature_hash: hash }

const base: Bisect = {
  bisect_id: 'bis_1',
  investigation_id: 'inv_1',
  status: 'RUNNING',
  good_commit: c0,
  bad_commit: c3,
  range_size: 4,
  repeats: 2,
  steps: [],
  candidates: [],
  assumptions: ['First-parent history only.', 'One regression.'],
  created_at: '2026-12-02T10:00:00Z',
}

const found: Bisect = {
  ...base,
  status: 'FOUND',
  last_good_commit: c0,
  first_bad_commit: c1,
  evidence_hash: hash,
  completed_at: '2026-12-02T10:01:00Z',
  steps: [
    { step: 1, commit_sha: c0, position: 0, outcome: 'PASS', reason: 'the service answers HTTP_422', runs: [run, run], evidence_hash: hash },
    {
      step: 2, commit_sha: c1, position: 1, outcome: 'FAIL', reason: "the incident's strict signature",
      runs: [{ ...run, outcome_class: 'HTTP_500_RECOVERED', reproduction_status: 'MATCHED' }], evidence_hash: hash,
    },
  ],
}

function api(over: Partial<BisectApi> = {}): BisectApi {
  return { get: vi.fn().mockResolvedValue(null), start: vi.fn().mockResolvedValue(base), ...over }
}

describe('bisect panel (P2-03)', () => {
  it('offers no action on fixture data', () => {
    const a = api()
    render(<BisectPanel investigationId="inv_1" sourceKind="fixtures" api={a} />)
    expect(screen.queryByRole('button', { name: /start bisect/i })).not.toBeInTheDocument()
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(a.get).not.toHaveBeenCalled()
  })

  it('starts a bisect with the good commit and repeats the user chose', async () => {
    const a = api()
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={a} pollMs={60_000} />)
    await userEvent.type(await screen.findByLabelText(/good commit/i), c0)
    await userEvent.selectOptions(screen.getByLabelText(/repeats/i), '3')
    await userEvent.click(screen.getByRole('button', { name: 'Start bisect' }))
    expect(a.start).toHaveBeenCalledWith('inv_1', { good_commit: c0, repeats: 3 })
    expect(await screen.findByText(/RUNNING/)).toBeInTheDocument()
  })

  it('leaves the good commit out when it is empty, so the server uses the J07 previous commit', async () => {
    const a = api()
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={a} pollMs={60_000} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Start bisect' }))
    expect(a.start).toHaveBeenCalledWith('inv_1', { repeats: 2 })
  })

  it('refuses a good commit that is not a full SHA before calling the API', async () => {
    const a = api()
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={a} />)
    await userEvent.type(await screen.findByLabelText(/good commit/i), '08aef5cc')
    expect(screen.getByRole('button', { name: 'Start bisect' })).toBeDisabled()
    expect(screen.getByText(/40 lowercase hex/i)).toBeInTheDocument()
    expect(a.start).not.toHaveBeenCalled()
  })

  it('shows a refusal from the API', async () => {
    const a = api({ start: vi.fn().mockRejectedValue(new Error('HTTP 409 (INVESTIGATION_ACTIVE: not finished)')) })
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={a} />)
    await userEvent.click(await screen.findByRole('button', { name: 'Start bisect' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('INVESTIGATION_ACTIVE')
  })

  it('shows a FOUND boundary, every step and the assumptions', async () => {
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={api({ get: vi.fn().mockResolvedValue(found) })} />)
    expect(await screen.findByText(/First failing commit/)).toHaveTextContent('f7f87e940252')
    expect(screen.getByText(/Last passing commit/)).toHaveTextContent('08aef5cc0c72')
    const rows = screen.getAllByRole('row')
    expect(rows).toHaveLength(3)
    expect(rows[1]).toHaveTextContent('PASS')
    expect(rows[2]).toHaveTextContent('FAIL')
    expect(rows[2]).toHaveTextContent('HTTP_500_RECOVERED')
    expect(screen.getByText('One regression.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start bisect' })).not.toBeInTheDocument()
  })

  it('names every candidate when the answer stays open', async () => {
    const open: Bisect = {
      ...found, status: 'INCONCLUSIVE', last_good_commit: undefined, first_bad_commit: undefined,
      candidates: [c1, c2], reason: 'every commit between was skipped',
    }
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={api({ get: vi.fn().mockResolvedValue(open) })} />)
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('INCONCLUSIVE')
    expect(status).toHaveTextContent('f7f87e940252')
    expect(status).toHaveTextContent('13503ddd5ed2')
    expect(status).toHaveTextContent('every commit between was skipped')
    expect(screen.queryByText(/First failing commit/)).not.toBeInTheDocument()
  })

  it('polls while RUNNING and stops once finished', async () => {
    const get = vi.fn().mockResolvedValueOnce(base).mockResolvedValue(found)
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={api({ get })} pollMs={10} />)
    expect(await screen.findByText(/First failing commit/)).toBeInTheDocument()
    const calls = get.mock.calls.length
    await new Promise((r) => setTimeout(r, 50))
    expect(get.mock.calls.length).toBe(calls)
  })

  it('shows a load failure instead of an empty form', async () => {
    render(<BisectPanel investigationId="inv_1" sourceKind="live" api={api({ get: vi.fn().mockRejectedValue(new Error('HTTP 500')) })} />)
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('HTTP 500'))
    expect(screen.queryByRole('button', { name: 'Start bisect' })).not.toBeInTheDocument()
  })
})
