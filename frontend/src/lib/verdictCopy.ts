// Plain-English wording for verdicts and provenance (judge-panel review, Phase 3 / DEC-021).
// The API keeps the precise codes; people see one headline and one sentence. Icon + word always,
// never color alone.
import type { components } from '../api/schema'

export type Verdict = components['schemas']['Verdict']

export interface VerdictCopy {
  icon: string
  headline: string
  meaning: string
  tone: 'proven' | 'guilty' | 'neutral' | 'caution'
}

export const verdictCopy: Record<Verdict, VerdictCopy> = {
  PROVEN: {
    icon: '⚖',
    headline: 'Proven',
    meaning:
      'The fix stopped the original failure and passed every required check against the business contract, including hidden tests it never saw.',
    tone: 'proven',
  },
  MITIGATED: {
    icon: '◑',
    headline: 'Crash prevented, cause unconfirmed',
    meaning:
      'Every check passed, but no experiment confirmed the root cause yet. The symptom is gone; the explanation is still a hypothesis.',
    tone: 'caution',
  },
  GUILTY: {
    icon: '✖',
    headline: 'Guilty',
    meaning: 'The fix broke a business rule or failed a check. It must not ship.',
    tone: 'guilty',
  },
  UNPROVEN: {
    icon: '👻',
    headline: 'Not proven: missing evidence',
    meaning:
      'The court could not establish the facts (for example the failure did not reproduce, or required context is missing). This is no claim either way.',
    tone: 'neutral',
  },
  NOT_EVALUATED: {
    icon: '…',
    headline: 'Not judged yet',
    meaning: 'No candidate fix has been put on trial.',
    tone: 'neutral',
  },
}

export type Provenance = 'LIVE' | 'REPLAY' | 'RECORDED' | 'FRESH'
export type RecordingOrigin = 'live-recorded' | 'hand-authored'

const knownReasonCopy: Record<string, string> = {
  'budget: investigation_deadline': 'The time budget ran out before the next attempt could be verified.',
  'budget: attempt_estimate': 'The estimated time for another attempt did not fit within the remaining investigation budget.',
  RECORDED_RESPONSE_UNAVAILABLE: 'No recording exists for this exact call in replay mode.',
  'adversarial_suite ERROR': 'Adversarial cases could not run, so the Judge failed closed with an error.',
  'adversarial_suite: ERROR': 'Adversarial cases could not run, so the Judge failed closed with an error.',
}

export function plainEnglishReason(code: string): string {
  const normalized = code.trim()
  return knownReasonCopy[normalized]
    ?? (normalized.includes('RECORDED_RESPONSE_UNAVAILABLE') ? knownReasonCopy.RECORDED_RESPONSE_UNAVAILABLE : undefined)
    ?? `Reason code: ${normalized}`
}

/**
 * Label for an agent message. A replay of a real model run and a hand-written script must never
 * look the same (review F-9). A REPLAY without an origin is treated as unverified, not as real.
 */
export function provenanceLabel(provenance: Provenance, origin?: RecordingOrigin): { text: string; caution: boolean } {
  if (provenance === 'LIVE') return { text: 'LIVE · model call', caution: false }
  if (provenance === 'FRESH') return { text: 'FRESH · deterministic service output', caution: false }
  if (provenance === 'RECORDED' || origin === 'live-recorded') {
    return { text: 'RECORDED · from a real model run', caution: false }
  }
  if (origin === 'hand-authored') {
    return { text: 'REPLAY · scripted example (hand-written, not model output)', caution: true }
  }
  return { text: 'REPLAY · origin unknown (treat as unverified)', caution: true }
}
