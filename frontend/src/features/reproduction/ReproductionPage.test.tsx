import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { App } from '../../App'
import { fixtureSource, type DataSource } from '../../api/source'
import { rateText, type ReproductionApi, type ReproductionTrial } from './reproductionApi'

function trial(over: Partial<ReproductionTrial>): ReproductionTrial {
  return {
    trial_id: 'rt_1',
    investigation_id: 'inv_1',
    status: 'RUNNING',
    runs_requested: 3,
    runs: [1, 2, 3].map((n) => ({ run_no: n, status: 'QUEUED' as const })),
    created_at: '2026-12-02T10:00:00Z',
    ...over,
  }
}

const done = trial({
  status: 'COMPLETED',
  classification: 'INTERMITTENT',
  rate: { reproduced: 2, observed: 3, lower: 0.094, upper: 0.992, confidence: 0.95, method: 'clopper-pearson' },
  infrastructure_errors: 0,
  statement: 'Reproduced 2 of 3 runs (95% interval 9.4% to 99.2%). The failure is intermittent: a single replay can miss it.',
  runs: [
    { run_no: 1, status: 'MATCHED', reason: "the incident's strict failure signature occurred", outcome_class: 'HTTP_500_RECOVERED', duration_ms: 7000 },
    { run_no: 2, status: 'MISMATCHED', reason: '[outcome_class: expected HTTP_500_RECOVERED, observed HTTP_201]', outcome_class: 'HTTP_201', duration_ms: 6500 },
    { run_no: 3, status: 'MATCHED', reason: "the incident's strict failure signature occurred", outcome_class: 'HTTP_500_RECOVERED', duration_ms: 7100 },
  ],
  completed_at: '2026-12-02T10:01:00Z',
})

function api(items: ReproductionTrial[] = []) {
  return { list: vi.fn<ReproductionApi['list']>().mockResolvedValue(items), start: vi.fn<ReproductionApi['start']>() }
}

const liveSource = (): DataSource => ({ ...fixtureSource(), kind: 'live' })

function open(reproductionApi: ReproductionApi, source: DataSource = liveSource()) {
  render(<App source={source} initialPath="/investigations/inv_1/reproduction" reproductionApi={reproductionApi} />)
}

afterEach(() => vi.useRealTimers())

describe('reproduction trials (P2-08, FR32, design §35.4)', () => {
  it('states a rate as k of n with its interval, never as a bare percentage', () => {
    expect(rateText(done.rate)).toBe('2 of 3 runs reproduced (95% interval 9.4% to 99.2%)')
    expect(rateText(undefined)).toBe('No run produced an observation')
  })

  it('needs the live API', async () => {
    const trials = api()
    open(trials, fixtureSource())
    expect(await screen.findByText(/need the live API/i)).toBeInTheDocument()
    expect(trials.list).not.toHaveBeenCalled()
    expect(screen.queryByRole('button', { name: /repeat the baseline/i })).not.toBeInTheDocument()
  })

  it('shows a completed trial with every run as an icon and a word', async () => {
    open(api([done]))
    const card = await screen.findByRole('article', { name: /trial rt_1/i })
    expect(within(card).getByText('2 of 3 runs reproduced (95% interval 9.4% to 99.2%)')).toBeInTheDocument()
    expect(within(card).getByText(/Intermittent/)).toBeInTheDocument()
    expect(within(card).getByText(/single replay can miss it/)).toBeInTheDocument()
    const runs = within(card).getAllByRole('listitem')
    expect(runs).toHaveLength(3)
    expect(runs[0]).toHaveTextContent('Run 1')
    expect(runs[0]).toHaveTextContent('Reproduced')
    expect(runs[1]).toHaveTextContent('Not reproduced')
    expect(runs[1]).toHaveTextContent('observed HTTP_201')
    expect(screen.getByText(/does not change the investigation/i)).toBeInTheDocument()
  })

  it('names runs that could not run and leaves them out of the count', async () => {
    open(
      api([
        trial({
          status: 'COMPLETED',
          classification: 'UNDETERMINED',
          infrastructure_errors: 2,
          statement: 'No run produced an observation.',
          runs: [
            { run_no: 1, status: 'ERROR', reason: 'the replay could not run: docker: daemon unavailable' },
            { run_no: 2, status: 'ERROR', reason: 'the investigation was cancelled' },
          ],
          runs_requested: 2,
        }),
      ]),
    )
    expect(await screen.findByText('No run produced an observation')).toBeInTheDocument()
    expect(screen.getByText(/Undetermined/)).toBeInTheDocument()
    expect(screen.getAllByText('Could not run')).toHaveLength(2)
    expect(screen.getByText(/daemon unavailable/)).toBeInTheDocument()
  })

  it('starts a trial with the chosen number of runs', async () => {
    const trials = api()
    trials.start.mockResolvedValue(trial({}))
    open(trials)
    const runs = await screen.findByLabelText('Runs')
    await userEvent.clear(runs)
    await userEvent.type(runs, '7')
    await userEvent.click(screen.getByRole('button', { name: 'Repeat the baseline' }))
    expect(trials.start).toHaveBeenCalledWith('inv_1', 7)
    await waitFor(() => expect(trials.list.mock.calls.length).toBeGreaterThanOrEqual(2))
  })

  it('refuses a run count outside 2 to 10 before asking the API', async () => {
    const trials = api()
    open(trials)
    const runs = await screen.findByLabelText('Runs')
    for (const bad of ['1', '11']) {
      await userEvent.clear(runs)
      await userEvent.type(runs, bad)
      await userEvent.click(screen.getByRole('button', { name: 'Repeat the baseline' }))
      expect(screen.getByRole('alert')).toHaveTextContent('2 to 10')
    }
    expect(trials.start).not.toHaveBeenCalled()
  })

  it('shows the API refusal', async () => {
    const trials = api()
    trials.start.mockRejectedValue(new Error('HTTP 409 (TRIAL_NOT_READY: the baseline has not been replayed yet)'))
    open(trials)
    await userEvent.click(await screen.findByRole('button', { name: 'Repeat the baseline' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('TRIAL_NOT_READY')
  })

  it('offers no new trial while one runs, and polls until it completes', async () => {
    vi.useFakeTimers()
    const trials = api()
    trials.list.mockResolvedValueOnce([trial({})]).mockResolvedValue([done])
    open(trials)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(screen.getByText('Running: 0 of 3 runs finished')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Repeat the baseline' })).not.toBeInTheDocument()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3100)
    })
    expect(screen.getByText('2 of 3 runs reproduced (95% interval 9.4% to 99.2%)')).toBeInTheDocument()
    const calls = trials.list.mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(trials.list.mock.calls.length).toBe(calls)
  })

  it('stops offering a trial at the limit of three', async () => {
    open(api([done, { ...done, trial_id: 'rt_2' }, { ...done, trial_id: 'rt_3' }]))
    expect(await screen.findByText(/limit of 3/i)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Repeat the baseline' })).not.toBeInTheDocument()
  })
})
