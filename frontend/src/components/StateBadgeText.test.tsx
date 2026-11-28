import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { Incident } from '../api/client'
import { StatusBadge, FidelityBadge } from './Badges'
import { DataSourceBadge } from './DataSourceBadge'
import { ProvenanceBadge } from './ProvenanceBadge'

describe('state and provenance badges', () => {
  it('gives every badge a readable text label in addition to its icon and color', () => {
    const statuses: Incident['status'][] = [
      'OPEN', 'REOPENED', 'ACKNOWLEDGED', 'INVESTIGATING', 'MITIGATED', 'RESOLVED',
    ]
    const fidelities: (Incident['fidelity_hint'])[] = ['HIGH', 'APPROXIMATE', 'FORENSIC', undefined]
    const { container } = render(
      <>
        {statuses.map((value) => <StatusBadge key={value} value={value} />)}
        {fidelities.map((value, index) => <FidelityBadge key={value ?? `unknown-${index}`} value={value} />)}
        <DataSourceBadge kind="fixtures" />
        <DataSourceBadge kind="live" />
        <ProvenanceBadge provenance="LIVE" />
        <ProvenanceBadge provenance="RECORDED" />
        <ProvenanceBadge provenance="REPLAY" origin="live-recorded" />
        <ProvenanceBadge provenance="REPLAY" origin="hand-authored" />
        <ProvenanceBadge provenance="FRESH" />
      </>,
    )

    const badges = [...container.querySelectorAll<HTMLElement>('[data-state-badge]')]
    expect(badges).toHaveLength(17)
    for (const badge of badges) {
      expect(badge.textContent?.trim()).not.toBe('')
    }
    expect(container).toHaveTextContent('Open')
    expect(container).toHaveTextContent('Faithful replay')
    expect(container).toHaveTextContent('Fidelity unknown')
    expect(container).toHaveTextContent('FIXTURE DATA')
    expect(container).toHaveTextContent('LIVE API')
    expect(container).toHaveTextContent('LIVE · model call')
    expect(container).toHaveTextContent('RECORDED · from a real model run')
    expect(container).toHaveTextContent('REPLAY · scripted example')
    expect(container).toHaveTextContent('FRESH · deterministic service output')
  })
})
