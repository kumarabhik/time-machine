import { useMemo, useState } from 'react'

import type { TimelineItem } from '../../api/client'
import { useDataSource } from '../../api/dataSourceCtx'
import { useAsync } from '../../api/useAsync'
import { Empty, ErrorState, Loading } from '../../components/States'
import { formatUtc, shortSha } from '../../lib/format'
import { chronological, stateAt, trackPosition } from './rewind'

const kindLabel: Record<TimelineItem['kind'], { icon: string; word: string; marker: string }> = {
  commit: { icon: '⎇', word: 'Commit', marker: 'bg-parchment-dim rounded-full' },
  deployment: { icon: '⇪', word: 'Deploy', marker: 'bg-candle' },
  failure: { icon: '✕', word: 'Failure', marker: 'bg-seal rotate-45' },
  incident_opened: { icon: '⚑', word: 'Incident', marker: 'bg-seal rounded-full' },
  incident_reopened: { icon: '↺', word: 'Reopened', marker: 'bg-seal rounded-full' },
  investigation: { icon: '⚖', word: 'Trial', marker: 'bg-proven' },
}

/** Timeline with a rewind scrubber (U03, §7.1, §28.6). */
export function TimelinePage() {
  const source = useDataSource()
  const state = useAsync(() => source.getTimeline(), [source])
  const ordered = useMemo(() => (state.status === 'ready' ? chronological(state.data.items) : []), [state])
  const [picked, setPicked] = useState<number | null>(null)
  const index = picked ?? ordered.length - 1
  const now = stateAt(ordered, index)

  return (
    <section aria-labelledby="timeline-title">
      <h1 id="timeline-title" className="font-display text-4xl">
        Timeline
      </h1>
      <p className="mt-1 text-sm text-parchment-dim">
        Rewind through commits, deployments and failures. A failure after a deploy is a lead, not proof.
      </p>

      <div className="mt-6">
        {state.status === 'loading' && <Loading what="timeline" />}
        {state.status === 'error' && <ErrorState error={state.error} />}
        {state.status === 'ready' && ordered.length === 0 && <Empty>Nothing has happened yet.</Empty>}
      </div>

      {now && (
        <>
          <div className="rounded-lg border border-panel bg-ink p-5">
            <div className="relative h-8" aria-hidden="true">
              <div className="absolute top-1/2 h-px w-full bg-parchment-dim/30" />
              {ordered.map((it, i) => (
                <span
                  key={it.id}
                  className={`absolute top-1/2 h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 ${kindLabel[it.kind].marker} ${
                    i > index ? 'opacity-25' : ''
                  }`}
                  style={{ left: `${trackPosition(ordered, i) * 100}%` }}
                />
              ))}
            </div>
            <label htmlFor="rewind" className="sr-only">
              Rewind to event
            </label>
            <input
              id="rewind"
              type="range"
              min={0}
              max={ordered.length - 1}
              step={1}
              value={index}
              onChange={(e) => setPicked(Number(e.target.value))}
              aria-valuetext={`${formatUtc(now.at.occurred_at)}: ${kindLabel[now.at.kind].word}: ${now.at.title}`}
              className="w-full accent-candle"
            />

            <dl className="mt-4 grid gap-3 text-sm sm:grid-cols-4" aria-label="State at the selected moment">
              <div>
                <dt className="text-xs uppercase tracking-wide text-parchment-dim">As of</dt>
                <dd>
                  <time dateTime={now.at.occurred_at}>{formatUtc(now.at.occurred_at)}</time>
                </dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-parchment-dim">Running deployment</dt>
                <dd className="font-mono">
                  {now.runningDeployment
                    ? `${now.runningDeployment.deployment_id ?? '?'} (${shortSha(now.runningDeployment.commit_sha)})`
                    : 'none yet'}
                </dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-parchment-dim">Latest commit</dt>
                <dd className="font-mono">{now.latestCommit ? shortSha(now.latestCommit.commit_sha) : 'none yet'}</dd>
              </div>
              <div>
                <dt className="text-xs uppercase tracking-wide text-parchment-dim">Failures so far</dt>
                <dd>{now.failuresSoFar}</dd>
              </div>
            </dl>
          </div>

          <ol className="mt-6 space-y-2" aria-label="Events, newest first">
            {[...ordered.keys()].reverse().map((i) => {
              const it = ordered[i] as TimelineItem
              const k = kindLabel[it.kind]
              const future = i > index
              return (
                <li
                  key={it.id}
                  aria-current={i === index ? 'step' : undefined}
                  className={`flex gap-3 rounded border p-3 ${it.kind === 'failure' ? 'border-seal/50' : 'border-panel'} ${
                    future ? 'opacity-40' : ''
                  } ${i === index ? 'ring-1 ring-candle' : ''}`}
                >
                  <span aria-hidden="true" className="w-5 text-center">
                    {k.icon}
                  </span>
                  <span className="w-20 shrink-0 text-xs uppercase tracking-wide text-parchment-dim">{k.word}</span>
                  <span className="text-sm">
                    {it.title}
                    {future && <span className="sr-only"> (after the selected moment)</span>}
                  </span>
                  <time className="ml-auto shrink-0 font-mono text-xs text-parchment-dim" dateTime={it.occurred_at}>
                    {formatUtc(it.occurred_at)}
                  </time>
                </li>
              )
            })}
          </ol>
        </>
      )}
    </section>
  )
}
