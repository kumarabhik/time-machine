import type { TimelineItem } from '../../api/client'

/** Oldest first; ties keep a stable order by id so the scrubber never jumps around. */
export function chronological(items: readonly TimelineItem[]): TimelineItem[] {
  return [...items].sort((a, b) => Date.parse(a.occurred_at) - Date.parse(b.occurred_at) || a.id.localeCompare(b.id))
}

export interface RewindState {
  at: TimelineItem
  runningDeployment: TimelineItem | null
  latestCommit: TimelineItem | null
  failuresSoFar: number
  incidentsOpened: number
}

/**
 * What the world looked like right after `ordered[index]` happened (§28.6 "Rewind").
 * Only events at or before that point count. A failure after a deploy is a lead, not proof (§7.1).
 */
export function stateAt(ordered: readonly TimelineItem[], index: number): RewindState | null {
  if (ordered.length === 0) return null
  const i = Math.min(Math.max(index, 0), ordered.length - 1)
  const upTo = ordered.slice(0, i + 1)
  const last = <K extends TimelineItem['kind']>(kind: K) => [...upTo].reverse().find((it) => it.kind === kind) ?? null
  return {
    at: ordered[i] as TimelineItem,
    runningDeployment: last('deployment'),
    latestCommit: last('commit'),
    failuresSoFar: upTo.filter((it) => it.kind === 'failure').length,
    incidentsOpened: upTo.filter((it) => it.kind === 'incident_opened' || it.kind === 'incident_reopened').length,
  }
}

/** Position of an item on the track, 0..1 by time (equal spacing when all times are equal). */
export function trackPosition(ordered: readonly TimelineItem[], index: number): number {
  if (ordered.length <= 1) return 0
  const first = Date.parse((ordered[0] as TimelineItem).occurred_at)
  const lastT = Date.parse((ordered[ordered.length - 1] as TimelineItem).occurred_at)
  if (lastT === first) return index / (ordered.length - 1)
  return (Date.parse((ordered[index] as TimelineItem).occurred_at) - first) / (lastT - first)
}
