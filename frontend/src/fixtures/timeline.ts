// Illustrative fixture timeline (typed against the contract). Labelled as fixtures in the UI.
import type { TimelinePage } from '../api/client'
import { C1, C2, C3 } from './incidents'

export const fixtureTimeline: TimelinePage = {
  next_cursor: null,
  items: [
    { id: 'evt_fx_r1', kind: 'failure', occurred_at: '2026-11-24T16:52:10Z', title: 'runtime.Error: integer divide by zero on /api/payments/{id}/refund', commit_sha: C3, deployment_id: 'deploy_104', incident_id: 'inc_fx_refund' },
    { id: 'dep_fx_104', kind: 'deployment', occurred_at: '2026-11-24T16:45:00Z', title: 'Deploy deploy_104 (6416d3f) to production', commit_sha: C3, deployment_id: 'deploy_104' },
    { id: 'cmt_fx_c3', kind: 'commit', occurred_at: '2026-11-24T16:40:00Z', title: 'feat(refund): return refund progress percentage', commit_sha: C3 },
    { id: 'evt_fx_n1', kind: 'failure', occurred_at: '2026-11-24T14:20:03Z', title: 'runtime.Error: invalid memory address or nil pointer dereference on /api/payments', commit_sha: C2, deployment_id: 'deploy_103', incident_id: 'inc_fx_customer' },
    { id: 'dep_fx_103', kind: 'deployment', occurred_at: '2026-11-24T14:15:00Z', title: 'Deploy deploy_103 (13503dd) to production', commit_sha: C2, deployment_id: 'deploy_103' },
    { id: 'cmt_fx_c2', kind: 'commit', occurred_at: '2026-11-24T14:05:00Z', title: 'refactor(payments): drop redundant customer existence check', commit_sha: C2 },
    { id: 'evt_fx_z1', kind: 'failure', occurred_at: '2026-11-24T11:32:04Z', title: 'runtime.Error: integer divide by zero on /api/payments', commit_sha: C1, deployment_id: 'deploy_102', incident_id: 'inc_fx_installments' },
    { id: 'dep_fx_102', kind: 'deployment', occurred_at: '2026-11-24T11:30:00Z', title: 'Deploy deploy_102 (f7f87e9) to production', commit_sha: C1, deployment_id: 'deploy_102' },
    { id: 'cmt_fx_c1', kind: 'commit', occurred_at: '2026-11-24T11:15:00Z', title: 'feat(payments): support deferred plans with zero installments', commit_sha: C1 },
  ],
}
