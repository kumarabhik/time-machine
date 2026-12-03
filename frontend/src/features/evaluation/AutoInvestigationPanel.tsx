import { useEffect, useState } from 'react'

import { liveAutoInvestigationApi, type AutoInvestigationApi, type AutoInvestigationStatus } from './autoInvestigationApi'

type Load = { kind: 'loading' } | { kind: 'error'; message: string } | { kind: 'ready'; status: AutoInvestigationStatus }

/** Automatic investigation of fresh incidents (P2-14): status only; it is configured on the server. */
export function AutoInvestigationPanel({ projectId, api = liveAutoInvestigationApi }: { projectId: string; api?: AutoInvestigationApi }) {
  const [load, setLoad] = useState<Load>({ kind: 'loading' })
  useEffect(() => {
    let stop = false
    api.get(projectId).then(
      (status) => !stop && setLoad({ kind: 'ready', status }),
      (err: unknown) => !stop && setLoad({ kind: 'error', message: err instanceof Error ? err.message : String(err) }),
    )
    return () => {
      stop = true
    }
  }, [api, projectId])

  return (
    <section className="courtroom-panel p-4 text-sm" aria-labelledby="auto-title">
      <h2 id="auto-title" className="courtroom-heading text-xl">Automatic investigation</h2>
      {load.kind === 'loading' ? (
        <p className="mt-2">Loading…</p>
      ) : load.kind === 'error' ? (
        <p role="alert" className="mt-2">The status could not be read: {load.message}</p>
      ) : load.status.enabled ? (
        <p role="status" className="mt-2">
          <strong>On</strong>: fresh incidents seen in the last {load.status.lookback_hours} hours are investigated once each, in{' '}
          <code>{load.status.mode}</code> mode, {load.status.started_last_hour} of {load.status.max_per_hour} this hour (per organization).
        </p>
      ) : (
        <p role="status" className="mt-2">
          <strong>Off</strong>: nothing starts by itself. A server operator switches it on with <code>TM_AUTO_INVESTIGATE=on</code> and a
          user who holds start_investigation.
        </p>
      )}
    </section>
  )
}
