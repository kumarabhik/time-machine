import { describe, expect, it, vi } from 'vitest'

import type { InvestigationEvent } from './investigationEvents'
import { parseSseBlock, watchLiveInvestigationEvents } from './investigationEvents'

const first: InvestigationEvent = {
  sequence: 1,
  event_type: 'status',
  payload: { stage: 'detective', status: 'active' },
  created_at: '2026-11-28T10:00:00Z',
}

const second: InvestigationEvent = {
  sequence: 2,
  event_type: 'agent_message',
  payload: { role: 'detective', message: 'Evidence received.' },
  provenance: 'LIVE',
  created_at: '2026-11-28T10:00:01Z',
}

describe('investigation event transport', () => {
  it('parses generated InvestigationEvent data and drops malformed blocks', () => {
    expect(parseSseBlock(`id: 1\nevent: status\ndata: ${JSON.stringify(first)}`)).toEqual(first)
    expect(parseSseBlock('data: not-json')).toBeNull()
    expect(parseSseBlock(`data: ${JSON.stringify({ sequence: 1, event_type: 'secret', payload: {}, created_at: 'now' })}`)).toBeNull()
  })

  it('polls after an SSE disconnect and reconnects with Last-Event-ID', async () => {
    const seen: InvestigationEvent[] = []
    const states: string[] = []
    let sseCalls = 0
    let resolveResumed: (() => void) | undefined
    const resumed = new Promise<void>((resolve) => { resolveResumed = resolve })
    const fetchImpl: typeof fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), 'http://court.test')
      if (url.searchParams.has('after')) {
        expect(url.pathname).toBe('/api/v1/investigations/inv-1/events')
        expect(url.searchParams.get('after')).toBe('1')
        expect(new Headers(init?.headers).get('Accept')).toBe('application/json')
        return new Response(JSON.stringify({ items: [first, second] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }

      sseCalls += 1
      expect(new Headers(init?.headers).get('Authorization')).toBe('Bearer fixture-token')
      expect(new Headers(init?.headers).get('Accept')).toBe('text/event-stream')
      if (sseCalls === 1) {
        const body = `data: ${JSON.stringify(first)}\n\n`
        return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      }
      expect(new Headers(init?.headers).get('Last-Event-ID')).toBe('2')
      resolveResumed?.()
      return new Response('', { status: 503 })
    })

    const stop = watchLiveInvestigationEvents(
      'inv-1',
      {
        onEvent: (event) => seen.push(event),
        onState: (state) => states.push(state),
      },
      { token: 'fixture-token', fetchImpl, baseUrl: 'http://court.test/api/v1', reconnectDelayMs: 0 },
    )
    try {
      await Promise.race([
        resumed,
        new Promise<never>((_, reject) => setTimeout(() => reject(new Error('SSE did not reconnect')), 2000)),
      ])
    } finally {
      stop()
    }

    expect(seen.map((event) => event.sequence)).toEqual([1, 2])
    expect(states).toContain('reconnecting')
    expect(states).toContain('polling')
    expect(sseCalls).toBe(2)
  })

  it.each(['COMPLETED', 'FAILED', 'CANCELLED', 'UNRESOLVED', 'INCONCLUSIVE'] as const)(
    'stops reconnecting after terminal status %s', async (status) => {
      let sseCalls = 0
      let pollCalls = 0
      const terminal: InvestigationEvent = {
        sequence: 1,
        event_type: 'status',
        payload: { to: status, investigation_status: status },
        created_at: '2026-11-28T10:00:02Z',
      }
      const fetchImpl: typeof fetch = vi.fn(async (input) => {
        const url = new URL(String(input), 'http://court.test')
        if (url.searchParams.has('after')) {
          pollCalls += 1
          return new Response(JSON.stringify({ items: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          })
        }
        sseCalls += 1
        return new Response(`data: ${JSON.stringify(terminal)}\n\n`, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        })
      })
      const states: string[] = []
      const stop = watchLiveInvestigationEvents('inv-done', {
        onEvent: () => undefined,
        onState: (state) => states.push(state),
      }, { fetchImpl, baseUrl: 'http://court.test/api/v1', reconnectDelayMs: 0 })
      await new Promise((resolve) => setTimeout(resolve, 30))
      stop()

      expect(sseCalls).toBe(1)
      expect(pollCalls).toBe(0)
      expect(states).not.toContain('reconnecting')
    },
  )
})
