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

  it('parses the requested guest status fields without a generated schema change', async () => {
    const fetchImpl: typeof fetch = async (_input, init) => {
      expect(new Headers(init?.headers).get('Authorization')).toBe('Bearer test-token')
      return new Response(JSON.stringify({ mode: 'replay', guest: true, rate_limit_per_minute: 8, kill_switch: false }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }
    const source = liveSource(createApiClient('test-token'), { token: 'test-token', fetchImpl })

    await expect(source.getDemoStatus()).resolves.toEqual({
      mode: 'replay', guest: true, rate_limit_per_minute: 8, kill_switch: false,
    })
  })

  it('returns HTTP 501 from reset so the docket can show the pending state and refresh', async () => {
    const fetchImpl: typeof fetch = async () => new Response('', { status: 501 })
    const source = liveSource(createApiClient(undefined), { fetchImpl })

    await expect(source.resetDemoSession()).resolves.toEqual({ status: 501 })
  })
})
