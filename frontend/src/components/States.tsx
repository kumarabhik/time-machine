/** Loading, error and empty states: every screen shows one of these instead of a blank page. */
export function Loading({ what }: { what: string }) {
  return (
    <p role="status" className="font-mono text-sm text-parchment-dim">
      Loading {what}…
    </p>
  )
}

export function ErrorState({ error }: { error: Error }) {
  return (
    <div role="alert" className="rounded border border-seal/60 bg-seal/10 p-4 text-sm">
      <p className="font-semibold">⚠ Could not load data</p>
      <p className="mt-1 font-mono text-xs text-parchment-dim">{error.message}</p>
    </div>
  )
}

export function Empty({ children }: { children: string }) {
  return <p className="rounded border border-panel p-6 text-center text-parchment-dim">{children}</p>
}
