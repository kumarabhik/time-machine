import type { components } from './schema'

export type InvestigationEvent = components['schemas']['InvestigationEvent']
export type EventStreamState = 'connecting' | 'connected' | 'polling' | 'reconnecting' | 'error'

export interface EventStreamListener {
  onEvent(event: InvestigationEvent): void
  onState(state: EventStreamState, error?: Error): void
}

const eventTypes = new Set<InvestigationEvent['event_type']>([
  'status',
  'feasibility',
  'replay_result',
  'agent_message',
  'patch',
  'case_result',
  'verdict',
  'ledger',
  'budget',
  'heartbeat',
  'error',
])
const terminalInvestigationStates = new Set([
  'COMPLETED',
  'FAILED',
  'CANCELLED',
  'UNRESOLVED',
  'INCONCLUSIVE',
])
// Matches MaxEventsPerPage in backend/internal/investigation/read.go.
const eventPageSize = 500

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isTerminalStatus(event: InvestigationEvent): boolean {
  if (event.event_type !== 'status') return false
  return ['investigation_status', 'to'].some((key) => {
    const value = event.payload[key]
    return typeof value === 'string' && terminalInvestigationStates.has(value)
  })
}

export function isInvestigationEvent(value: unknown): value is InvestigationEvent {
  if (!isRecord(value) || !Number.isInteger(value.sequence) || typeof value.created_at !== 'string') {
    return false
  }
  if (typeof value.event_type !== 'string' || !eventTypes.has(value.event_type as InvestigationEvent['event_type'])) {
    return false
  }
  if (!isRecord(value.payload)) return false
  return (
    value.provenance === undefined ||
    value.provenance === 'LIVE' ||
    value.provenance === 'REPLAY' ||
    value.provenance === 'RECORDED' ||
    value.provenance === 'FRESH'
  )
}

export function parseSseBlock(block: string): InvestigationEvent | null {
  const data = block
    .split(/\r?\n/)
    .filter((line) => line.startsWith('data:'))
    .map((line) => line.slice(5).replace(/^ /, ''))
    .join('\n')
  if (!data) return null
  let value: unknown
  try {
    value = JSON.parse(data)
  } catch {
    return null
  }
  return isInvestigationEvent(value) ? value : null
}

export function watchLiveInvestigationEvents(
  id: string,
  listener: EventStreamListener,
  options: { token?: string; fetchImpl?: typeof fetch; baseUrl?: string; reconnectDelayMs?: number } = {},
): () => void {
  const fetchImpl = options.fetchImpl ?? fetch
  const endpoint = `${(options.baseUrl ?? '/api/v1').replace(/\/$/, '')}/investigations/${encodeURIComponent(id)}/events`
  const headers: Record<string, string> = {}
  if (options.token) headers.Authorization = `Bearer ${options.token}`
  const controller = new AbortController()
  let lastSequence = 0

  const emit = (event: InvestigationEvent) => {
    if (controller.signal.aborted || event.sequence <= lastSequence) return
    lastSequence = event.sequence
    listener.onEvent(event)
    if (isTerminalStatus(event)) controller.abort()
  }

  async function consume(response: Response): Promise<void> {
    if (!response.ok) throw new Error(`Event stream returned HTTP ${response.status}.`)
    if (!response.headers.get('content-type')?.includes('text/event-stream') || !response.body) {
      throw new Error('Event stream response was not text/event-stream.')
    }
    listener.onState('connected')
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let pending = ''
    while (!controller.signal.aborted) {
      const { value, done } = await reader.read()
      if (done) break
      pending += decoder.decode(value, { stream: true })
      const blocks = pending.split(/\r?\n\r?\n/)
      pending = blocks.pop() ?? ''
      for (const block of blocks) {
        const event = parseSseBlock(block)
        if (event) emit(event)
      }
    }
    pending += decoder.decode()
    const finalEvent = parseSseBlock(pending)
    if (finalEvent) emit(finalEvent)
    if (!controller.signal.aborted) throw new Error('Event stream closed; reconnecting.')
  }

  async function pollOnce(): Promise<number> {
    const response = await fetchImpl(`${endpoint}?after=${lastSequence}`, {
      headers: { ...headers, Accept: 'application/json' },
      signal: controller.signal,
    })
    if (!response.ok) throw new Error(`Event polling returned HTTP ${response.status}.`)
    const body: unknown = await response.json()
    if (!isRecord(body) || !Array.isArray(body.items) || !body.items.every(isInvestigationEvent)) {
      throw new Error('Event polling returned an invalid event list.')
    }
    for (const event of body.items) emit(event)
    return body.items.length
  }

  async function delay(): Promise<void> {
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, options.reconnectDelayMs ?? 1000)
      controller.signal.addEventListener(
        'abort',
        () => {
          clearTimeout(timer)
          resolve()
        },
        { once: true },
      )
    })
  }

  async function run(): Promise<void> {
    listener.onState('connecting')
    try {
      let pageSize: number
      do {
        pageSize = await pollOnce()
      } while (pageSize === eventPageSize && !controller.signal.aborted)
    } catch (error) {
      if (controller.signal.aborted) return
      listener.onState('error', error instanceof Error ? error : new Error(String(error)))
    }
    while (!controller.signal.aborted) {
      try {
        const response = await fetchImpl(endpoint, {
          headers: {
            ...headers,
            Accept: 'text/event-stream',
            ...(lastSequence > 0 ? { 'Last-Event-ID': String(lastSequence) } : {}),
          },
          signal: controller.signal,
        })
        await consume(response)
        if (controller.signal.aborted) break
        listener.onState('connected')
      } catch (error) {
        if (controller.signal.aborted) break
        const connectionError = error instanceof Error ? error : new Error(String(error))
        listener.onState('reconnecting', connectionError)
        try {
          await pollOnce()
          if (!controller.signal.aborted) listener.onState('polling')
        } catch (pollError) {
          if (controller.signal.aborted) break
          listener.onState(
            'error',
            pollError instanceof Error ? pollError : new Error(String(pollError)),
          )
        }
        if (!controller.signal.aborted) await delay()
      }
    }
  }

  void Promise.resolve().then(() => {
    if (!controller.signal.aborted) void run()
  })
  return () => controller.abort()
}
