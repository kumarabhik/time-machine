import { describe, expect, it } from 'vitest'

import { ApiRequestError, liveSource } from './source'
import { createApiClient } from './client'

describe('demo endpoints', () => {
  it('keeps the Retry-After response header on a 429 investigation error', async () => {
    const client = createApiClient('test-token', async () => new Response(
      JSON.stringify({ code: 'RATE_LIMITED', message: 'slow down' }),
      { status: 429, headers: { 'Content-Type': 'application/json', 'Retry-After': '45' } },
    ), 'http://test.local/api/v1')
    const source = liveSource(client, { token: 'test-token' })

    await expect(source.startInvestigation('inc_test')).rejects.toMatchObject({
      status: 429,
      retryAfter: '45',
    } satisfies Partial<ApiRequestError>)
  })

  it('parses the generated guest status shape', async () => {
    const fetchImpl: typeof fetch = async (_input, init) => {
      expect(new Headers(init?.headers).get('Authorization')).toBe('Bearer test-token')
      return new Response(JSON.stringify({ mode: 'replay', guest: true, kill_switch: false, runs_per_hour: 3, runs_left_this_hour: 2, active_runs: 1, max_active_runs: 2 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }
    const source = liveSource(createApiClient('test-token'), { token: 'test-token', fetchImpl })

    await expect(source.getDemoStatus()).resolves.toEqual({
      mode: 'replay', guest: true, kill_switch: false, runs_per_hour: 3, runs_left_this_hour: 2, active_runs: 1, max_active_runs: 2,
    })
  })

  it('rejects an incomplete guest status instead of silently hiding its remaining runs', async () => {
    const fetchImpl: typeof fetch = async () => new Response(
      JSON.stringify({ mode: 'replay', guest: true, kill_switch: false, runs_per_hour: 3, active_runs: 0, max_active_runs: 2 }),
      { status: 200, headers: { 'Content-Type': 'application/json' } },
    )
    const source = liveSource(createApiClient(undefined), { fetchImpl })
    await expect(source.getDemoStatus()).rejects.toMatchObject({ code: 'INVALID_DEMO_STATUS' })
  })

  it('returns HTTP 501 from reset so the docket can show the pending state and refresh', async () => {
    const fetchImpl: typeof fetch = async () => new Response('', { status: 501 })
    const source = liveSource(createApiClient(undefined), { fetchImpl })

    await expect(source.resetDemoSession()).resolves.toEqual({ status: 501 })
  })

  it('returns reset refusal codes without relying on message text', async () => {
    const fetchImpl: typeof fetch = async () => new Response(
      JSON.stringify({ code: 'ACTIVE_INVESTIGATION', message: 'message may change', request_id: 'req' }),
      { status: 409, headers: { 'Content-Type': 'application/json' } },
    )
    const source = liveSource(createApiClient(undefined), { fetchImpl })
    await expect(source.resetDemoSession()).resolves.toMatchObject({ status: 409, code: 'ACTIVE_INVESTIGATION' })
  })

  it('keeps session reset same-origin and accepts the 204 cookie-setting response without a body', async () => {
    const fetchImpl: typeof fetch = async (input, init) => {
      expect(input).toBe('/api/v1/demo/session/reset')
      expect(init?.method).toBe('POST')
      expect(init?.credentials).toBe('same-origin')
      return new Response(null, { status: 204, headers: { 'Set-Cookie': 'httpOnly-session=server-managed' } })
    }
    const source = liveSource(createApiClient(undefined), { fetchImpl })
    await expect(source.resetDemoSession()).resolves.toEqual({ status: 204 })
  })

  it.each([
    [429, 'RUNS_PER_HOUR_LIMIT'], [429, 'GLOBAL_RUNS_PER_HOUR_LIMIT'], [429, 'ACTIVE_RUNS_LIMIT'],
    [503, 'DEMO_PAUSED'], [403, 'GUEST_REPLAY_ONLY'], [403, 'UNKNOWN_SESSION'],
  ] as const)('preserves start refusal code %s %s', async (status, code) => {
    const client = createApiClient(undefined, async () => new Response(
      JSON.stringify({ code, message: 'unstable message', request_id: 'req' }),
      { status, headers: { 'Content-Type': 'application/json', ...(status === 429 ? { 'Retry-After': '37' } : {}) } },
    ), 'http://test.local/api/v1')
    const source = liveSource(client)
    await expect(source.startInvestigation('inc_test')).rejects.toMatchObject({ status, code, ...(status === 429 ? { retryAfter: '37' } : {}) })
  })

  it('preserves cross-session cancellation refusal code', async () => {
    const client = createApiClient(undefined, async () => new Response(
      JSON.stringify({ code: 'NOT_YOUR_INVESTIGATION', message: 'unstable message', request_id: 'req' }),
      { status: 403, headers: { 'Content-Type': 'application/json' } },
    ), 'http://test.local/api/v1')
    const source = liveSource(client)
    await expect(source.cancelInvestigation('inv_other')).rejects.toMatchObject({ status: 403, code: 'NOT_YOUR_INVESTIGATION' })
  })

  it('preserves cross-session approximate-context refusal code', async () => {
    const client = createApiClient(undefined, async () => new Response(
      JSON.stringify({ code: 'NOT_YOUR_INVESTIGATION', message: 'unstable message', request_id: 'req' }),
      { status: 403, headers: { 'Content-Type': 'application/json' } },
    ), 'http://test.local/api/v1')
    const source = liveSource(client)
    await expect(source.proceedApproximate('inv_other')).rejects.toMatchObject({ status: 403, code: 'NOT_YOUR_INVESTIGATION' })
  })
})
