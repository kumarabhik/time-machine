import { provenanceLabel } from '../lib/verdictCopy'

export type AgentProvenance = 'LIVE' | 'REPLAY' | 'RECORDED' | 'FRESH'
export type AgentRecordingOrigin = 'live-recorded' | 'hand-authored'

/** An agent output's origin is visible as text and icon, not color alone (§33.14). */
export function ProvenanceBadge({
  provenance,
  origin,
}: {
  provenance: AgentProvenance
  origin?: AgentRecordingOrigin
}) {
  const label = provenanceLabel(provenance, origin)
  return (
    <span
      data-state-badge
      className={`courtroom-provenance ${label.caution ? 'courtroom-provenance--caution' : ''}`}
      aria-label={`Agent output provenance: ${label.text}`}
    >
      <span aria-hidden="true">{label.caution ? '⚠' : '◈'}</span>
      {label.text}
    </span>
  )
}

/** A small legend explains the three labels without claiming a specific run used them. */
export function ProvenanceLegend() {
  return (
    <aside className="courtroom-panel p-4" aria-labelledby="provenance-legend-title">
      <h2 id="provenance-legend-title" className="text-sm font-semibold">Agent response labels</h2>
      <ul className="mt-3 flex flex-wrap gap-3 text-xs">
        <li><ProvenanceBadge provenance="LIVE" /></li>
        <li><ProvenanceBadge provenance="REPLAY" origin="live-recorded" /></li>
        <li><ProvenanceBadge provenance="REPLAY" origin="hand-authored" /></li>
      </ul>
    </aside>
  )
}
