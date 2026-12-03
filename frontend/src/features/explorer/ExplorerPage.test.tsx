import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { ExplorerView } from './ExplorerPage'
import type { DependencyGraph, ExplorerApi, Trace, TraceList } from './explorerApi'

const t1 = 'a'.repeat(32)

const graph: DependencyGraph = {
  project_id: 'prj_demo',
  observed_runs: 4,
  services: [
    {
      service: 'payment-service',
      routes: ['POST /api/payments', 'POST /api/refunds'],
      dependencies: [
        {
          name: 'payment_gateway',
          observed_calls: 3,
          operations: [
            { operation: 'charge', endpoint: 'POST /v1/charges', declared: true, observed_calls: 3 },
            { operation: 'refund', endpoint: 'POST /v1/refunds', declared: true, observed_calls: 0 },
          ],
        },
        { name: 'fraud_api', observed_calls: 1, operations: [{ operation: 'check', declared: false, observed_calls: 1 }] },
      ],
    },
  ],
  notes: ['Observed calls are what the trusted mock recorder counted.'],
}

const traces: TraceList = {
  project_id: 'prj_demo',
  items: [{ trace_id: t1, events: 3, failures: 1, services: ['orders', 'payment-service'], incident_ids: ['inc_1'], first_seen: '2026-12-04T10:00:00Z', last_seen: '2026-12-04T10:00:02Z' }],
  notes: ['Span links are not stored, so the order is not a call tree.'],
}

const trace: Trace = {
  project_id: 'prj_demo',
  trace_id: t1,
  services: ['orders', 'payment-service'],
  events: [
    { event_id: 'evt_1', service: 'orders', event_type: 'http_request_completed', environment: 'production', occurred_at: '2026-12-04T10:00:00Z', clock_skew: false, incident_ids: [] },
    { event_id: 'evt_2', service: 'payment-service', event_type: 'http_request_failed', environment: 'production', occurred_at: '2026-12-04T10:00:01Z', clock_skew: true, error_type: 'runtime.Error', incident_ids: ['inc_1'] },
  ],
  notes: [],
}

function api(over: Partial<ExplorerApi> = {}): ExplorerApi {
  return {
    graph: vi.fn().mockResolvedValue(graph),
    traces: vi.fn().mockResolvedValue(traces),
    trace: vi.fn().mockResolvedValue(trace),
    ...over,
  }
}

describe('explorer (P2-12, P2-16)', () => {
  it('offers nothing on fixture data and calls no API', () => {
    const a = api()
    render(<ExplorerView sourceKind="fixtures" projectId="prj_demo" api={a} />)
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(a.graph).not.toHaveBeenCalled()
    expect(a.traces).not.toHaveBeenCalled()
  })

  it('shows each dependency with its observed calls, and marks an undeclared one', async () => {
    render(<ExplorerView sourceKind="live" projectId="prj_demo" api={api()} />)
    const table = await screen.findByRole('table', { name: 'Dependencies of payment-service' })
    const rows = within(table).getAllByRole('row')
    expect(rows).toHaveLength(4)
    expect(rows[1]).toHaveTextContent('payment_gateway.charge')
    expect(rows[1]).toHaveTextContent('POST /v1/charges')
    expect(rows[1]).toHaveTextContent('3')
    expect(rows[2]).toHaveTextContent('0')
    expect(rows[3]).toHaveTextContent('fraud_api.check')
    expect(rows[3]).toHaveTextContent('UNDECLARED')
    expect(screen.getByText(/4 sandbox runs/)).toBeInTheDocument()
    expect(screen.getByText('POST /api/refunds', { exact: false })).toBeInTheDocument()
  })

  it('lists traces and opens one, showing every event and the clock-skew flag', async () => {
    const a = api()
    render(<ExplorerView sourceKind="live" projectId="prj_demo" api={a} />)
    await userEvent.click(await screen.findByRole('button', { name: new RegExp(t1.slice(0, 12)) }))
    expect(a.trace).toHaveBeenCalledWith('prj_demo', t1)
    const events = await screen.findByRole('table', { name: `Events of trace ${t1}` })
    const rows = within(events).getAllByRole('row')
    expect(rows).toHaveLength(3)
    expect(rows[2]).toHaveTextContent('runtime.Error')
    expect(rows[2]).toHaveTextContent('inc_1')
    expect(rows[2]).toHaveTextContent('clock skew')
    expect(screen.getByText(/not a call tree/)).toBeInTheDocument()
  })

  it('shows a load failure for each section on its own', async () => {
    render(<ExplorerView sourceKind="live" projectId="prj_demo" api={api({ graph: vi.fn().mockRejectedValue(new Error('HTTP 500')) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('HTTP 500')
    expect(await screen.findByRole('button', { name: new RegExp(t1.slice(0, 12)) })).toBeInTheDocument()
  })

  it('says when there are no traces', async () => {
    render(<ExplorerView sourceKind="live" projectId="prj_demo" api={api({ traces: vi.fn().mockResolvedValue({ ...traces, items: [] }) })} />)
    expect(await screen.findByText(/No stored event carries a trace ID/)).toBeInTheDocument()
  })
})
