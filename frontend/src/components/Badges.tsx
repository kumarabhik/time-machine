import type { Incident } from '../api/client'

type Fidelity = NonNullable<Incident['fidelity_hint']>
type Status = Incident['status']

const fidelity: Record<Fidelity, { icon: string; word: string; cls: string; help: string }> = {
  HIGH: { icon: '●', word: 'Faithful replay', cls: 'border-proven/60 text-proven', help: 'All inputs on the failing path were captured' },
  APPROXIMATE: {
    icon: '◐',
    word: 'Approximate replay',
    cls: 'border-candle/60 text-candle',
    help: 'Some inputs are synthetic, inferred or redacted; assumptions are disclosed',
  },
  FORENSIC: {
    icon: '👻',
    word: "Evidence only, can't replay",
    cls: 'border-ghost/60 text-ghost',
    help: 'Required context is missing: no replay-validation claim is possible',
  },
}

/** Replay fidelity (§2.2): icon + word, never color alone. */
export function FidelityBadge({ value }: { value: Incident['fidelity_hint'] }) {
  if (!value) {
    return <span data-state-badge className="rounded border border-panel px-2 py-0.5 text-xs text-parchment-dim">? Fidelity unknown</span>
  }
  const f = fidelity[value]
  return (
    <span data-state-badge title={f.help} className={`inline-flex items-center gap-1 rounded border px-2 py-0.5 text-xs ${f.cls}`}>
      <span aria-hidden="true">{f.icon}</span>
      {f.word}
    </span>
  )
}

const status: Record<Status, { icon: string; word: string; cls: string }> = {
  OPEN: { icon: '⚑', word: 'Open', cls: 'text-seal' },
  REOPENED: { icon: '↺', word: 'Reopened', cls: 'text-seal' },
  ACKNOWLEDGED: { icon: '✓', word: 'Acknowledged', cls: 'text-candle' },
  INVESTIGATING: { icon: '⚖', word: 'On trial', cls: 'text-candle' },
  MITIGATED: { icon: '◑', word: 'Mitigated', cls: 'text-parchment-dim' },
  RESOLVED: { icon: '✔', word: 'Resolved', cls: 'text-proven' },
}

export function StatusBadge({ value }: { value: Status }) {
  const s = status[value]
  return (
    <span data-state-badge className={`inline-flex items-center gap-1 text-xs font-semibold uppercase tracking-wide ${s.cls}`}>
      <span aria-hidden="true">{s.icon}</span>
      {s.word}
    </span>
  )
}
