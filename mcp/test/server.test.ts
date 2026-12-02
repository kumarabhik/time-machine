import assert from 'node:assert/strict'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

import { Client, InMemoryTransport } from '@modelcontextprotocol/client'
import { StdioClientTransport } from '@modelcontextprotocol/client/stdio'

import { type ApiOptions, TimeMachineApi } from '../src/api.js'
import { createTimeMachineServer } from '../src/server.js'

async function withClient(api: TimeMachineApi, run: (client: Client) => Promise<void>): Promise<void> {
  const [clientTransport, serverTransport] = InMemoryTransport.createLinkedPair()
  const server = createTimeMachineServer(api)
  const client = new Client({ name: 'time-machine-test', version: '1.0.0' })
  await server.connect(serverTransport)
  await client.connect(clientTransport)
  try {
    await run(client)
  } finally {
    await client.close()
    await server.close()
  }
}

function apiOptions(fetcher: typeof fetch): ApiOptions {
  return {
    baseUrl: 'http://tm.test/api/v1',
    projectId: 'prj_demo',
    token: 'test-token',
    fetcher,
  }
}

test('MCP exposes API-only incident, replay, trial, and verdict tools', async () => {
  const requests: { url: URL; init: RequestInit }[] = []
  const responseBody = { id: 'inc/a', evidence: [{ content: 'untrusted text' }] }
  const fetcher: typeof fetch = async (input, init = {}) => {
    requests.push({ url: new URL(input.toString()), init })
    return Response.json(responseBody)
  }
  const api = new TimeMachineApi(apiOptions(fetcher))

  await withClient(api, async (client) => {
    const { tools } = await client.listTools()
    const names = tools.map((tool) => tool.name)
    assert.deepEqual(names, [
      'list_incidents',
      'get_incident',
      'start_investigation',
      'get_investigation',
      'get_replay_results',
      'get_trial',
      'get_verdict_report',
    ])
    const result = await client.callTool({ name: 'get_incident', arguments: { incidentId: 'inc/a' } })
    assert.equal(result.isError, undefined)
    assert.deepEqual(JSON.parse(result.content[0]?.type === 'text' ? result.content[0].text : '{}'), responseBody)
  })

  assert.equal(requests.length, 1)
  assert.equal(requests[0]?.url.pathname, '/api/v1/incidents/inc%2Fa')
  assert.equal(new Headers(requests[0]?.init.headers).get('Authorization'), 'Bearer test-token')
})

test('starting an investigation uses the API idempotency header and explicit mode', async () => {
  let request: { url: URL; init: RequestInit } | undefined
  const fetcher: typeof fetch = async (input, init = {}) => {
    request = { url: new URL(input.toString()), init }
    return Response.json({ investigation_id: 'inv-1' }, { status: 202 })
  }

  await new TimeMachineApi(apiOptions(fetcher)).startInvestigation('inc-1', 'reproduce_only')

  assert.equal(request?.url.pathname, '/api/v1/incidents/inc-1/investigations')
  assert.equal(request?.init.method, 'POST')
  const headers = new Headers(request?.init.headers)
  assert.match(headers.get('Idempotency-Key') ?? '', /^mcp-/)
  assert.equal(headers.get('Authorization'), 'Bearer test-token')
  assert.deepEqual(JSON.parse(String(request?.init.body)), {
    mode: 'reproduce_only',
    max_patch_attempts: 3,
    allow_approximate_replay: false,
  })
})

test('API failure is returned as an MCP error without echoing the response body', async () => {
  const fetcher: typeof fetch = async () => new Response(JSON.stringify({ message: 'untrusted response content' }), { status: 401 })
  const api = new TimeMachineApi(apiOptions(fetcher))

  await withClient(api, async (client) => {
    const result = await client.callTool({ name: 'get_trial', arguments: { investigationId: 'inv-1' } })
    assert.equal(result.isError, true)
    const message = result.content[0]?.type === 'text' ? result.content[0].text : ''
    assert.match(message, /HTTP 401/)
    assert.doesNotMatch(message, /untrusted response content/)
  })
})

test('the built server starts on MCP stdio and advertises its tools', async () => {
  const serverPath = resolve(dirname(fileURLToPath(import.meta.url)), '../src/index.js')
  const client = new Client({ name: 'stdio-smoke-test', version: '1.0.0' })
  await client.connect(new StdioClientTransport({ command: process.execPath, args: [serverPath] }))
  try {
    const { tools } = await client.listTools()
    assert.ok(tools.some((tool) => tool.name === 'get_verdict_report'))
  } finally {
    await client.close()
  }
})

test('opt-in compose integration calls every tool against the replay API', {
  skip: process.env.TM_RUN_API_INTEGRATION !== '1',
}, async () => {
  const baseUrl = process.env.TM_API_BASE_URL ?? 'http://127.0.0.1:18080/api/v1'
  const token = process.env.TM_API_TOKEN
  assert.ok(token, 'TM_API_TOKEN must be set to the development admin token')

  const statusResponse = await fetch(new URL('demo/status', baseUrl.endsWith('/') ? baseUrl : `${baseUrl}/`), {
    headers: { Authorization: `Bearer ${token}` },
  })
  assert.equal(statusResponse.status, 200)
  assert.equal((await statusResponse.json() as { mode?: string }).mode, 'replay')

  const api = new TimeMachineApi({
    baseUrl,
    projectId: process.env.TM_PROJECT_ID ?? 'prj_demo',
    token,
  })
  await withClient(api, async (client) => {
    const { tools } = await client.listTools()
    assert.deepEqual(tools.map((tool) => tool.name), [
      'list_incidents',
      'get_incident',
      'start_investigation',
      'get_investigation',
      'get_replay_results',
      'get_trial',
      'get_verdict_report',
    ])

    async function callJson(name: string, args: Record<string, string> = {}): Promise<Record<string, unknown>> {
      const result = await client.callTool({ name, arguments: args })
      assert.equal(result.isError, undefined, `${name} returned an API error`)
      const block = result.content[0]
      assert.ok(block?.type === 'text', `${name} returned no JSON text`)
      return JSON.parse(block.text) as Record<string, unknown>
    }

    const projectId = process.env.TM_PROJECT_ID ?? 'prj_demo'
    const docket = await callJson('list_incidents', { projectId })
    const items = docket.items
    assert.ok(Array.isArray(items) && items.length > 0, 'compose API has no incidents to test')
    const incident = items.find((item) => {
      if (typeof item !== 'object' || item === null) return false
      return !('active_investigation_id' in item) || !item.active_investigation_id
    }) as { id?: string } | undefined
    assert.ok(incident?.id, 'compose API has no incident without an active investigation')

    const incidentDetail = await callJson('get_incident', { incidentId: incident.id })
    assert.equal(incidentDetail.id, incident.id)
    const started = await callJson('start_investigation', {
      incidentId: incident.id,
      mode: 'reproduce_only',
    })
    assert.equal(started.incident_id, incident.id)
    assert.equal(typeof started.investigation_id, 'string')
    const investigationId = started.investigation_id as string

    try {
      for (const name of ['get_investigation', 'get_replay_results', 'get_trial', 'get_verdict_report']) {
        const result = await callJson(name, { investigationId })
        if (name === 'get_investigation') {
          assert.equal(result.id, investigationId)
        } else if (name === 'get_replay_results') {
          assert.ok(Array.isArray(result.runs))
        } else {
          assert.equal(result.investigation_id, investigationId, `${name} returned a different investigation`)
        }
      }
    } finally {
      const cancelUrl = new URL(`investigations/${encodeURIComponent(investigationId)}/cancel`, baseUrl.endsWith('/') ? baseUrl : `${baseUrl}/`)
      const cancelled = await fetch(cancelUrl, {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}` },
      })
      assert.equal(cancelled.status, 202, 'compose API did not accept cleanup of the test investigation')
    }
  })
})
