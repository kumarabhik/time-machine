import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import type { Incident, TimelinePage } from './api/client'
import { createApiClient } from './api/client'
import { type DataSource, fixtureSource, liveSource, sourceFromEnv } from './api/source'
import { App } from './App'

function stubSource(over: Partial<DataSource>): DataSource {
  return { ...fixtureSource(), ...over }
}

describe('App shell', () => {
  it('always labels fixture data as fixtures, never as a live run', async () => {
    render(<App source={fixtureSource()} initialPath="/" />)
    expect(await screen.findByRole('status', { name: /fixture data, not a live run/i })).toHaveTextContent('FIXTURE DATA')
  })

  it('labels the live API source', async () => {
    render(<App source={stubSource({ kind: 'live' })} initialPath="/" />)
    expect(await screen.findByRole('status', { name: /live api/i })).toBeInTheDocument()
  })

  it('renders the docket from the data source', async () => {
    render(<App source={fixtureSource()} initialPath="/" />)
    const list = await screen.findByRole('list')
    expect(within(list).getAllByRole('listitem')).toHaveLength(4)
    expect(screen.getByText(/nil pointer dereference/)).toBeInTheDocument()
  })

  it('shows empty and error states instead of a blank page', async () => {
    const { unmount } = render(<App source={stubSource({ listIncidents: async () => [] })} initialPath="/" />)
    expect(await screen.findByText(/court is quiet/i)).toBeInTheDocument()
    unmount()
    render(<App source={stubSource({ listIncidents: async () => Promise.reject(new Error('boom')) })} initialPath="/" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('boom')
  })

  it('navigates to the timeline with icon + word labels', async () => {
    render(<App source={fixtureSource()} initialPath="/" />)
    await userEvent.click(await screen.findByRole('link', { name: 'Timeline' }))
    expect(await screen.findByRole('heading', { name: 'Timeline' })).toBeInTheDocument()
    expect(screen.getAllByText('Failure').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Deploy').length).toBeGreaterThan(0)
  })

  it('keeps primary navigation reachable in keyboard order', async () => {
    const user = userEvent.setup()
    render(<App source={fixtureSource()} initialPath="/" />)

    await user.tab()
    expect(document.activeElement).toHaveAttribute('href', '#main')
    await user.tab()
    expect(document.activeElement).toHaveTextContent('Docket')
  })
})

describe('data sources', () => {
  it('defaults to fixtures and switches to live only when asked', () => {
    expect(sourceFromEnv({}).kind).toBe('fixtures')
    expect(sourceFromEnv({ VITE_DATA_SOURCE: 'live', VITE_TM_TOKEN: 't' }).kind).toBe('live')
  })

  it('live source sends the bearer token to the contract path and surfaces API errors', async () => {
    const calls: Request[] = []
    const fakeFetch: typeof fetch = async (input) => {
      const req = input as Request
      calls.push(req)
      if (req.url.endsWith('/incidents')) {
        const body: { items: Incident[] } = { items: [] }
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response(JSON.stringify({ code: 'UNAUTHORIZED', message: 'nope', request_id: 'r' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      })
    }
    const src = liveSource(createApiClient('secret-token', fakeFetch, 'http://tm.test/api/v1'))
    await expect(src.listIncidents()).resolves.toEqual([])
    const first = calls[0]
    if (!first) throw new Error('no request was sent')
    expect(new URL(first.url).pathname).toBe('/api/v1/projects/prj_demo/incidents')
    expect(first.headers.get('Authorization')).toBe('Bearer secret-token')
    await expect(src.getTimeline()).rejects.toMatchObject({ status: 401, code: 'UNAUTHORIZED' })
  })

  it('fixture timeline is newest first', async () => {
    const page: TimelinePage = await fixtureSource().getTimeline()
    const times = page.items.map((i) => Date.parse(i.occurred_at))
    expect([...times].sort((a, b) => b - a)).toEqual(times)
  })
})
