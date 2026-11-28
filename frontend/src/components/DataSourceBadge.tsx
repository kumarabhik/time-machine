import type { SourceKind } from '../api/source'

/** Always-visible provenance of everything on screen: fixtures are never presented as a live run. */
export function DataSourceBadge({ kind }: { kind: SourceKind }) {
  const fixtures = kind === 'fixtures'
  return (
    <span
      data-state-badge
      role="status"
      aria-label={fixtures ? 'Data source: fixture data, not a live run' : 'Data source: live API'}
      className={`inline-flex items-center gap-1.5 rounded border px-2 py-0.5 font-mono text-xs ${
        fixtures ? 'border-candle/60 text-candle' : 'border-proven/60 text-proven'
      }`}
    >
      <span aria-hidden="true">{fixtures ? '◇' : '●'}</span>
      {fixtures ? 'FIXTURE DATA' : 'LIVE API'}
    </span>
  )
}
