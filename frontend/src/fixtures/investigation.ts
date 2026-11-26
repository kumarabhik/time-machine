// Recorded fixture: the zero-installments investigation waiting for approval of an APPROXIMATE
// replay. The input statuses match what the worker's manifest stage produced for the demo case
// (SYSTEMS.md RES-037). Shown only with the "fixtures" data-source badge.
import type { FeasibilityReport, Investigation } from '../api/client'

export const fixtureInvestigation: Investigation = {
  id: 'inv_fixture_zero_installments',
  incident_id: 'inc_fixture_zero_installments',
  state: 'WAITING_FOR_CONTEXT',
  version: 4,
  mode: 'reproduce_and_repair',
  llm_mode: 'replay',
  created_at: '2026-11-24T11:40:00Z',
  started_at: '2026-11-24T11:40:01Z',
  completed_at: null,
  failure_reason: null,
  dimensions: {
    investigation_status: 'RUNNING',
    reproduction_status: 'NOT_ATTEMPTED',
    replay_fidelity: 'APPROXIMATE',
    candidate_verdict: 'NOT_EVALUATED',
    causal_confidence: 'NONE',
    infrastructure_status: 'HEALTHY',
    human_decision: 'PENDING',
  },
}

export const fixtureFeasibility: FeasibilityReport = {
  fidelity: 'APPROXIMATE',
  can_replay: true,
  requires_confirmation: true,
  message: 'APPROXIMATE: db_pre_state is SYNTHETIC, payment_gateway_responses is MISSING; provide them or proceed explicitly',
  inputs: [
    { name: 'clock', status: 'CAPTURED', required: true, on_code_path: true },
    { name: 'commit', status: 'CAPTURED', required: true, on_code_path: true },
    { name: 'db_pre_state', status: 'SYNTHETIC', required: true, on_code_path: true, note: 'lowers fidelity' },
    { name: 'payment_gateway_responses', status: 'MISSING', required: false, on_code_path: true, note: 'lowers fidelity' },
    { name: 'request_body', status: 'CAPTURED', required: true, on_code_path: true },
    { name: 'rng_seed', status: 'INFERRED', required: false, on_code_path: false },
  ],
}
