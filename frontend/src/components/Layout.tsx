import { NavLink, Outlet } from 'react-router-dom'

import { useDataSource } from '../api/dataSourceCtx'
import { DataSourceBadge } from './DataSourceBadge'

const links = [
  { to: '/', label: 'Docket' },
  { to: '/timeline', label: 'Timeline' },
  { to: '/evaluation', label: 'Evaluation' },
  { to: '/explorer', label: 'Explorer' },
]

export function Layout() {
  const source = useDataSource()
  return (
    <div className="min-h-full bg-night">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:bg-ink focus:p-2">
        Skip to content
      </a>
      <header className="border-b border-panel bg-ink">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-6 px-6 py-4">
          <div>
            <p className="font-display text-2xl tracking-wide text-parchment">Time Machine</p>
            <p className="font-mono text-xs text-parchment-dim">Patch Court · Rewind. Reproduce. Repair. Prove it.</p>
          </div>
          <nav aria-label="Main" className="flex gap-4">
            {links.map((l) => (
              <NavLink
                key={l.to}
                to={l.to}
                end
                className={({ isActive }) =>
                  `rounded px-2 py-1 text-sm ${isActive ? 'bg-panel text-candle' : 'text-parchment-dim hover:text-parchment'}`
                }
              >
                {l.label}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto">
            <DataSourceBadge kind={source.kind} />
          </div>
        </div>
      </header>
      <main id="main" className="mx-auto max-w-6xl px-6 py-8">
        <Outlet />
      </main>
    </div>
  )
}
