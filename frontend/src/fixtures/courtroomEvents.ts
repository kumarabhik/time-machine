import type { InvestigationEvent } from '../api/investigationEvents'

export const fixtureCourtroomEvents: InvestigationEvent[] = [
  {
    sequence: 1,
    event_type: 'status',
    payload: { stage: 'detective', status: 'active', holdout_count: 7 },
    created_at: '2026-11-28T10:00:00Z',
  },
  {
    sequence: 2,
    event_type: 'agent_message',
    payload: {
      role: 'detective',
      message: 'The baseline failure is supported by the recorded evidence.',
      recording: { origin: 'hand-authored', model: 'fixture', prompt_hash: 'fixture-only' },
    },
    provenance: 'REPLAY',
    created_at: '2026-11-28T10:00:01Z',
  },
  {
    sequence: 3,
    event_type: 'agent_message',
    payload: {
      role: 'prosecutor',
      message: 'Visible cases cover invalid and valid payment inputs.',
      recording: { origin: 'hand-authored', model: 'fixture', prompt_hash: 'fixture-only' },
    },
    provenance: 'REPLAY',
    created_at: '2026-11-28T10:00:02Z',
  },
  {
    sequence: 4,
    event_type: 'patch',
    payload: { attempt_number: 1, status: 'PROPOSED' },
    created_at: '2026-11-28T10:00:03Z',
  },
  {
    sequence: 5,
    event_type: 'case_result',
    payload: { case_id: 'P1', state: 'FAIL', outcome_class: 'HTTP_500_RECOVERED' },
    created_at: '2026-11-28T10:00:04Z',
  },
]
