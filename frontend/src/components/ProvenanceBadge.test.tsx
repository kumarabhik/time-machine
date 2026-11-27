import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ProvenanceBadge } from './ProvenanceBadge'

describe('agent provenance labels (U08)', () => {
  it('shows LIVE, RECORDED, and scripted REPLAY as distinct readable labels', () => {
    const { rerender } = render(<ProvenanceBadge provenance="LIVE" />)
    expect(screen.getByRole('generic', { name: /LIVE · model call/i })).toBeInTheDocument()

    rerender(<ProvenanceBadge provenance="REPLAY" origin="live-recorded" />)
    expect(screen.getByRole('generic', { name: /RECORDED · from a real model run/i })).toBeInTheDocument()

    rerender(<ProvenanceBadge provenance="REPLAY" origin="hand-authored" />)
    expect(screen.getByRole('generic', { name: /REPLAY · scripted example/i })).toHaveTextContent(/not model output/i)
  })

  it('warns when a replay origin is unavailable', () => {
    render(<ProvenanceBadge provenance="REPLAY" />)
    expect(screen.getByRole('generic', { name: /origin unknown.*unverified/i })).toBeInTheDocument()
  })
})
