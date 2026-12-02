import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { App } from '../../App'
import { fixtureSource, type DataSource } from '../../api/source'
import { describeDelta, type Branch, type BranchApi } from './branchApi'

const failing = '13503ddd5ed2a448ec495779557c4db7c620e62f'
const other = 'f7f87e9402521c19d7f340bf946f9e32b740cef5'

const asDelta = (value: unknown) => value as Branch['delta']

function branch(over: Partial<Branch>): Branch {
  return {
    branch_id: 'br_1',
    investigation_id: 'inv_1',
    parent: 'baseline',
    kind: 'COMMIT',
    label: 'the previous commit',
    delta: asDelta({ commit_sha: other }),
    delta_hash: `sha256:${'a'.repeat(64)}`,
    assumptions: ['the same scenario, fixture, random seed, frozen clock and recorded dependencies as the baseline'],
    status: 'QUEUED',
    fidelity: 'APPROXIMATE',
    created_at: '2026-12-02T10:00:00Z',
    ...over,
  }
}

function api(items: Branch[] = []) {
  return { list: vi.fn<BranchApi['list']>().mockResolvedValue(items), create: vi.fn<BranchApi['create']>() }
}

const liveSource = (): DataSource => ({ ...fixtureSource(), kind: 'live' })

function open(branches: BranchApi, source = liveSource()) {
  render(<App source={source} initialPath="/investigations/inv_1/branches" branchApi={branches} />)
}

afterEach(() => vi.useRealTimers())

describe('branching timelines (P2-01, design §24.2)', () => {
  it('describes the one factor a branch changes', () => {
    expect(describeDelta(branch({}))).toBe(`Commit ${other.slice(0, 7)}`)
    expect(
      describeDelta(branch({ kind: 'REQUEST_OVERRIDE', delta: asDelta({ request_override: { path: '/api/payments', body: { installments: 1 } } }) })),
    ).toBe('Request: path /api/payments, body {"installments":1}')
  })

  it('needs the live API and offers no form on fixture data', async () => {
    const branches = api()
    open(branches, { ...fixtureSource() })
    expect(await screen.findByText(/need the live API/i)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /replay this branch/i })).not.toBeInTheDocument()
    expect(branches.list).not.toHaveBeenCalled()
  })

  it('shows each result in plain words, with the reason, and never claims a cause', async () => {
    open(
      api([
        branch({ branch_id: 'br_1', label: 'previous commit', status: 'COMPLETED', result: { comparison: 'FAILURE_GONE', reason: 'the original failure disappears and the service answers HTTP_422', outcome_class: 'HTTP_422', http_status: 422, commit_sha: other } }),
        branch({ branch_id: 'br_2', label: 'one installment', kind: 'REQUEST_OVERRIDE', delta: asDelta({ request_override: { body: { installments: 1 } } }), status: 'COMPLETED', result: { comparison: 'SAME_FAILURE', reason: 'the incident\'s strict failure signature occurs again' } }),
        branch({ branch_id: 'br_3', label: 'old schema', status: 'INCOMPATIBLE', result: { comparison: 'NOT_RUN', reason: 'migrations differs between aaaaaaaaaaaa and 13503ddd5ed2' } }),
        branch({ branch_id: 'br_4', label: 'timeout', status: 'COMPLETED', result: { comparison: 'DIFFERENT_FAILURE', reason: 'the branch fails differently from the incident: TIMEOUT' } }),
      ]),
    )
    const cards = await screen.findAllByRole('listitem', { name: /branch/i })
    expect(cards).toHaveLength(4)
    const card = (i: number) => cards[i] as HTMLElement
    expect(within(card(0)).getByText(/The failure did not happen/)).toBeInTheDocument()
    expect(within(card(0)).getByText(/does not by itself prove the cause/)).toBeInTheDocument()
    expect(within(card(0)).getByText(/original failure disappears/)).toBeInTheDocument()
    expect(within(card(1)).getByText(/Same failure/)).toBeInTheDocument()
    expect(within(card(2)).getByText(/Not run/)).toBeInTheDocument()
    expect(within(card(2)).getByText(/migrations differs/)).toBeInTheDocument()
    expect(within(card(3)).getByText(/different failure/i)).toBeInTheDocument()
    expect(screen.getByText('4 of 5 branches used')).toBeInTheDocument()
    expect(screen.getByText(/trusted runner/i)).toBeInTheDocument()
  })

  it('shows a branch that is waiting or replaying without a result', async () => {
    open(api([branch({ status: 'QUEUED' }), branch({ branch_id: 'br_2', delta_hash: `sha256:${'b'.repeat(64)}`, status: 'RUNNING' })]))
    expect(await screen.findByText('Waiting for a worker')).toBeInTheDocument()
    expect(screen.getByText('Replaying')).toBeInTheDocument()
  })

  it('asks for a commit branch and reloads the list', async () => {
    const branches = api()
    branches.create.mockResolvedValue(branch({}))
    open(branches)
    await userEvent.type(await screen.findByLabelText('Label'), 'the previous commit')
    await userEvent.type(screen.getByLabelText('Commit'), other)
    await userEvent.click(screen.getByRole('button', { name: 'Replay this branch' }))
    expect(branches.create).toHaveBeenCalledWith('inv_1', { kind: 'COMMIT', label: 'the previous commit', commit_sha: other })
    await waitFor(() => expect(branches.list.mock.calls.length).toBeGreaterThanOrEqual(2))
  })

  it('asks for a request branch with a JSON body', async () => {
    const branches = api()
    branches.create.mockResolvedValue(branch({ kind: 'REQUEST_OVERRIDE' }))
    open(branches)
    await userEvent.selectOptions(await screen.findByLabelText('Change'), 'REQUEST_OVERRIDE')
    await userEvent.type(screen.getByLabelText('Label'), 'one installment')
    await userEvent.click(screen.getByLabelText('Body (a JSON merge patch)'))
    await userEvent.paste('{"installments":1}')
    await userEvent.click(screen.getByRole('button', { name: 'Replay this branch' }))
    expect(branches.create).toHaveBeenCalledWith('inv_1', {
      kind: 'REQUEST_OVERRIDE',
      label: 'one installment',
      request_override: { body: { installments: 1 } },
    })
  })

  it('refuses bad input before asking the API', async () => {
    const branches = api()
    open(branches)
    await userEvent.click(await screen.findByRole('button', { name: 'Replay this branch' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Give the branch a label')
    await userEvent.type(screen.getByLabelText('Label'), 'x')
    await userEvent.type(screen.getByLabelText('Commit'), 'f7f87e9')
    await userEvent.click(screen.getByRole('button', { name: 'Replay this branch' }))
    expect(screen.getByRole('alert')).toHaveTextContent('40 lowercase hex characters')
    await userEvent.selectOptions(screen.getByLabelText('Change'), 'REQUEST_OVERRIDE')
    await userEvent.click(screen.getByLabelText('Body (a JSON merge patch)'))
    await userEvent.paste('{not json')
    await userEvent.click(screen.getByRole('button', { name: 'Replay this branch' }))
    expect(screen.getByRole('alert')).toHaveTextContent('not valid JSON')
    expect(branches.create).not.toHaveBeenCalled()
  })

  it('shows the API refusal', async () => {
    const branches = api()
    branches.create.mockRejectedValue(new Error('HTTP 409 (BRANCH_NOT_READY: the investigation is not ready for branches: it is QUEUED)'))
    open(branches)
    await userEvent.type(await screen.findByLabelText('Label'), 'x')
    await userEvent.type(screen.getByLabelText('Commit'), failing)
    await userEvent.click(screen.getByRole('button', { name: 'Replay this branch' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('BRANCH_NOT_READY')
  })

  it('stops offering the form at five branches', async () => {
    const five = ['1', '2', '3', '4', '5'].map((n) => branch({ branch_id: `br_${n}`, delta_hash: `sha256:${n.repeat(64)}`, label: `b${n}` }))
    open(api(five))
    expect(await screen.findByText('5 of 5 branches used')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Replay this branch' })).not.toBeInTheDocument()
    expect(screen.getByText(/limit of 5/i)).toBeInTheDocument()
  })

  it('refreshes while a branch is running and stops when all are settled', async () => {
    vi.useFakeTimers()
    const branches = api()
    branches.list
      .mockResolvedValueOnce([branch({ status: 'RUNNING' })])
      .mockResolvedValue([branch({ status: 'COMPLETED', result: { comparison: 'FAILURE_GONE', reason: 'gone' } })])
    open(branches)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(screen.getByText('Replaying')).toBeInTheDocument()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3100)
    })
    expect(screen.getByText(/The failure did not happen/)).toBeInTheDocument()
    const calls = branches.list.mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(branches.list.mock.calls.length).toBe(calls)
  })
})
