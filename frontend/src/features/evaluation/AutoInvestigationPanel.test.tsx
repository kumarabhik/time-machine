import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { AutoInvestigationPanel } from './AutoInvestigationPanel'
import type { AutoInvestigationApi, AutoInvestigationStatus } from './autoInvestigationApi'

const on: AutoInvestigationStatus = { project_id: 'prj_demo', enabled: true, mode: 'reproduce_only', max_per_hour: 3, lookback_hours: 24, started_last_hour: 1 }

const api = (get: AutoInvestigationApi['get']): AutoInvestigationApi => ({ get })

describe('automatic investigation panel (P2-14)', () => {
  it('shows the mode and the quota used when on', async () => {
    render(<AutoInvestigationPanel projectId="prj_demo" api={api(vi.fn().mockResolvedValue(on))} />)
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('On')
    expect(status).toHaveTextContent('reproduce_only')
    expect(status).toHaveTextContent('1 of 3 this hour')
    expect(status).toHaveTextContent('last 24 hours')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('says it is off, and how it is switched on', async () => {
    render(<AutoInvestigationPanel projectId="prj_demo" api={api(vi.fn().mockResolvedValue({ ...on, enabled: false, started_last_hour: 0 }))} />)
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('Off')
    expect(status).toHaveTextContent('TM_AUTO_INVESTIGATE')
  })

  it('shows a load failure', async () => {
    render(<AutoInvestigationPanel projectId="prj_demo" api={api(vi.fn().mockRejectedValue(new Error('HTTP 501')))} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('HTTP 501')
  })
})
