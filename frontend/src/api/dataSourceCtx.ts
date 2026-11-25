import { createContext, useContext } from 'react'

import type { DataSource } from './source'

export const DataSourceCtx = createContext<DataSource | null>(null)

export function useDataSource(): DataSource {
  const source = useContext(DataSourceCtx)
  if (!source) throw new Error('useDataSource must be used inside <DataSourceProvider>')
  return source
}
