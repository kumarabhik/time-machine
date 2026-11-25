import type { ReactNode } from 'react'

import { DataSourceCtx } from './dataSourceCtx'
import type { DataSource } from './source'

export function DataSourceProvider({ source, children }: { source: DataSource; children: ReactNode }) {
  return <DataSourceCtx.Provider value={source}>{children}</DataSourceCtx.Provider>
}
