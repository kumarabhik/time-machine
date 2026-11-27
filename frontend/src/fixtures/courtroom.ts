import type { Report, ResultsBundle } from '../api/source'
import { C1 } from './incidents'

export const fixtureCounterfactual: ResultsBundle = {
  runs: [
    {
      id: 'run_fixture_previous',
      run_type: 'PREVIOUS_COMMIT',
      commit_sha: '48c8f88',
      status: 'COMPLETED',
      outcome: { outcome_class: 'HTTP_422', http_status: 422, reproduction_status: 'MISMATCHED' },
    },
    {
      id: 'run_fixture_failing',
      run_type: 'BASELINE',
      commit_sha: C1,
      status: 'COMPLETED',
      outcome: { outcome_class: 'HTTP_500_RECOVERED', http_status: 500, reproduction_status: 'MATCHED' },
    },
    {
      id: 'run_fixture_candidate',
      run_type: 'CANDIDATE',
      commit_sha: C1,
      status: 'COMPLETED',
      patch_id: 'patch_fixture_candidate',
      outcome: { outcome_class: 'HTTP_422', http_status: 422, reproduction_status: 'MISMATCHED' },
      executions: [
        { case_id: 'PT001', repeat_no: 1, outcome_class: 'HTTP_422', state: 'PASS' },
        { case_id: 'PT002', repeat_no: 1, outcome_class: 'HTTP_201', state: 'PASS' },
      ],
    },
  ],
}

export const fixtureReport: Report = {
  investigation_id: 'inv_fixture_zero_installments',
  dimensions: {
    investigation_status: 'RUNNING',
    reproduction_status: 'NOT_ATTEMPTED',
    replay_fidelity: 'APPROXIMATE',
    candidate_verdict: 'NOT_EVALUATED',
    causal_confidence: 'NONE',
    infrastructure_status: 'HEALTHY',
    human_decision: 'PENDING',
  },
  scope_statement: 'Fixture report only; this investigation has not completed a trial.',
  production_deployment: 'not performed',
  ledger: [],
  limitations: ['This fixture is illustrative; it is not evidence from a live investigation.'],
}
