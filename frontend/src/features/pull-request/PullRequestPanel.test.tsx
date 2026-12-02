import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import type { Trial } from '../../api/source'
import { PullRequestPanel } from './PullRequestPanel'
import { provenPatchId, type PullRequestPlan } from './pullRequestApi'

const trial: Trial = {
  investigation_id: 'inv_1',
  prosecutor_cases: [],
  attempts: [
    { attempt_number: 1, patch_id: 'pat_fake_fix', verdict: { verdict: 'GUILTY' } },
    { attempt_number: 2, patch_id: 'pat_real_fix', verdict: { verdict: 'PROVEN' } },
  ],
}

const plan: PullRequestPlan = {
  id: 'prq_1',
  patch_id: 'pat_real_fix',
  investigation_id: 'inv_1',
  dry_run: true,
  sent: false,
  repository: null,
  base_commit: '6416d3f25e8f6c89fac9017f9b581ab0bf072a81',
  base_branch: 'main',
  branch: 'timemachine/pat_real_fix',
  title: 'fix(payment-service): patch PROVEN by Time Machine (inv_1, attempt 2)',
  body: '## Time Machine: PROVEN patch\n\n**Not deployed to production.**',
  commit: {
    message: 'fix(payment-service): patch pat_real_fix',
    tree_hash: 'sha256:abc',
    files: [{ path: 'refund/service.go', sha256: 'a'.repeat(64), content: 'return 409' }],
  },
  approval: { approved_by: 'usr_admin', approved_at: '2026-12-02T09:30:00Z', audit_event_id: 'aud_1', ledger_entry: 'E021' },
  number: null,
  url: null,
}

describe('pull request panel (P2-04)', () => {
  it('finds the last PROVEN attempt and nothing else', () => {
    expect(provenPatchId(trial)).toBe('pat_real_fix')
    expect(provenPatchId({ ...trial, attempts: trial.attempts.slice(0, 1) })).toBeUndefined()
    expect(provenPatchId(undefined)).toBeUndefined()
  })

  it.each(['GUILTY', 'UNPROVEN', 'MITIGATED', 'NOT_EVALUATED'])('shows nothing for %s', (verdict) => {
    const { container } = render(<PullRequestPanel verdict={verdict} trial={trial} sourceKind="live" request={vi.fn()} />)
    expect(container).toBeEmptyDOMElement()
  })

  it('offers no action on fixture data', () => {
    const request = vi.fn()
    render(<PullRequestPanel verdict="PROVEN" trial={trial} sourceKind="fixtures" request={request} />)
    expect(screen.queryByRole('button', { name: /create pr/i })).not.toBeInTheDocument()
    expect(screen.getByText(/need the live API/i)).toBeInTheDocument()
  })

  it('offers no action when the trial names no PROVEN patch', () => {
    render(<PullRequestPanel verdict="PROVEN" trial={{ ...trial, attempts: [] }} sourceKind="live" request={vi.fn()} />)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('asks for a dry run of the PROVEN patch and shows the plan, labelled as not sent', async () => {
    const request = vi.fn().mockResolvedValue(plan)
    render(<PullRequestPanel verdict="PROVEN" trial={trial} sourceKind="live" request={request} />)
    await userEvent.click(screen.getByRole('button', { name: 'Create PR (dry run)' }))
    expect(request).toHaveBeenCalledWith('pat_real_fix')
    expect(await screen.findByText('DRY RUN: nothing was sent to GitHub.')).toBeInTheDocument()
    expect(screen.getByText(/timemachine\/pat_real_fix/)).toBeInTheDocument()
    expect(screen.getByText('not configured')).toBeInTheDocument()
    expect(screen.getByText(/usr_admin/)).toHaveTextContent('ledger E021')
    expect(screen.getByText(/Not deployed to production/)).toBeInTheDocument()
    expect(screen.getByText('refund/service.go', { exact: false })).toBeInTheDocument()
  })

  it('shows a refusal and explains the explicit grant', async () => {
    const request = vi.fn().mockRejectedValue(new Error('HTTP 403 (FORBIDDEN: creating a pull request needs the create_pr permission)'))
    render(<PullRequestPanel verdict="PROVEN" trial={trial} sourceKind="live" request={request} />)
    await userEvent.click(screen.getByRole('button', { name: 'Create PR (dry run)' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('was not prepared: HTTP 403')
    expect(alert).toHaveTextContent('explicit create_pr grant')
    expect(screen.queryByText(/DRY RUN/)).not.toBeInTheDocument()
  })
})
