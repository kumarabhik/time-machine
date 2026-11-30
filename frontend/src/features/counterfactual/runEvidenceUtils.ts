import type { ResultsBundle } from '../../api/source'

type ResultRun = ResultsBundle['runs'][number]

export function isHoldoutOnlyRun(run: ResultRun): boolean {
  return Boolean(run.executions?.length && run.executions.every((execution) => execution.suite === 'holdout'))
}
