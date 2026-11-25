import { useEffect, useState } from 'react'

export type AsyncState<T> =
  | { status: 'loading' }
  | { status: 'error'; error: Error }
  | { status: 'ready'; data: T }

type Settled<T> = Exclude<AsyncState<T>, { status: 'loading' }>

function sameDeps(a: readonly unknown[], b: readonly unknown[]): boolean {
  return a.length === b.length && a.every((v, i) => Object.is(v, b[i]))
}

/**
 * Runs load() when deps change. "loading" is derived (the stored result belongs to older deps),
 * so no state is set synchronously inside the effect, and results of superseded runs are ignored.
 */
export function useAsync<T>(load: () => Promise<T>, deps: readonly unknown[]): AsyncState<T> {
  const [result, setResult] = useState<{ deps: readonly unknown[]; state: Settled<T> } | null>(null)
  useEffect(() => {
    let current = true
    load().then(
      (data) => current && setResult({ deps, state: { status: 'ready', data } }),
      (error: unknown) =>
        current &&
        setResult({ deps, state: { status: 'error', error: error instanceof Error ? error : new Error(String(error)) } }),
    )
    return () => {
      current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- callers pass explicit deps
  }, deps)
  if (!result || !sameDeps(result.deps, deps)) return { status: 'loading' }
  return result.state
}
