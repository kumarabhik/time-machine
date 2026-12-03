import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { LedgerIntegrity } from './LedgerIntegrity'
import type { LedgerApi, LedgerVerification } from './ledgerApi'

const hash = `sha256:${'a'.repeat(64)}`
const note = 'Without an anchor, a rewrite of the whole table is not detected.'
const assumptions = [note]

const valid: LedgerVerification = {
  investigation_id: 'inv_1', status: 'VALID', entries: 9, chained: 9, legacy: 0, head_key: 'E009', head_hash: hash,
  anchor: { status: 'NOT_ANCHORED' }, assumptions,
}

function api(over: Partial<LedgerApi> = {}): LedgerApi {
  return {
    verify: vi.fn().mockResolvedValue(valid),
    anchor: vi.fn().mockResolvedValue({ investigation_id: 'inv_1', head_key: 'E009', head_hash: hash, entries: 9, anchored_at: '2026-12-04T01:00:00Z', location: 'inv_1.jsonl' }),
    ...over,
  }
}

describe('ledger integrity (P2-28)', () => {
  it('offers nothing on fixture data and never calls the API', () => {
    const a = api()
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="fixtures" api={a} />)
    expect(screen.getByText(/needs the live API/i)).toBeInTheDocument()
    expect(a.verify).not.toHaveBeenCalled()
  })

  it('shows a valid chain with its counts, its head and the assumptions', async () => {
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="live" api={api()} />)
    expect(await screen.findByText('VALID')).toBeInTheDocument()
    expect(screen.getByText(/9 entries, 9 hash-linked, 0 written before the chain/i)).toBeInTheDocument()
    expect(screen.getByText(/NOT_ANCHORED/)).toBeInTheDocument()
    expect(screen.getByText(note)).toBeInTheDocument()
  })

  it('shows a broken chain as an alert naming the first bad entry', async () => {
    const broken: LedgerVerification = { ...valid, status: 'BROKEN', failure: { entry_key: 'E004', reason: 'entry hash does not match its content' } }
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="live" api={api({ verify: vi.fn().mockResolvedValue(broken) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/E004.*entry hash does not match its content/)
    expect(screen.queryByRole('button', { name: /anchor/i })).not.toBeInTheDocument()
  })

  it('says legacy entries are not proven instead of calling the ledger valid', async () => {
    const legacy: LedgerVerification = { ...valid, status: 'LEGACY_UNCHAINED', entries: 3, chained: 0, legacy: 3, head_hash: undefined }
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="live" api={api({ verify: vi.fn().mockResolvedValue(legacy) })} />)
    expect(await screen.findByText('LEGACY_UNCHAINED')).toBeInTheDocument()
    expect(screen.getByText(/written before the chain existed.*not proven/i)).toBeInTheDocument()
  })

  it('treats an unreadable verification as an error, not as valid', async () => {
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="live" api={api({ verify: vi.fn().mockRejectedValue(new Error('HTTP 500 (INTERNAL: boom)')) })} />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/could not be verified.*500/i)
    expect(screen.queryByText('VALID')).not.toBeInTheDocument()
  })

  it('anchors the head and re-verifies', async () => {
    const user = userEvent.setup()
    const verify = vi.fn().mockResolvedValueOnce(valid).mockResolvedValueOnce({ ...valid, anchor: { status: 'ANCHORED', head_key: 'E009', head_hash: hash } })
    const a = api({ verify })
    render(<LedgerIntegrity investigationId="inv_1" sourceKind="live" api={a} />)
    await user.click(await screen.findByRole('button', { name: /anchor the head/i }))
    expect(a.anchor).toHaveBeenCalledWith('inv_1')
    expect(await screen.findByText(/ANCHORED at E009/)).toBeInTheDocument()
  })

  it('explains who may anchor when the API answers 403', async () => {
    const user = userEvent.setup()
    const denied = api({ anchor: vi.fn().mockRejectedValue(new Error('HTTP 403 (FORBIDDEN: no)')) })
    render(<LedgerIntegrity investigationId="inv_2" sourceKind="live" api={denied} />)
    await user.click(await screen.findByRole('button', { name: /anchor the head/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/needs configure \(admin\)/i)
  })
})