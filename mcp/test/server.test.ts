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
