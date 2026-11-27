import { describe, expect, it } from 'vitest'

import { provenanceLabel, verdictCopy } from './verdictCopy'

describe('verdict copy', () => {
  it('covers every verdict code with an icon, a headline and one sentence', () => {
    for (const [code, c] of Object.entries(verdictCopy)) {
      expect(c.icon, code).not.toBe('')
      expect(c.headline, code).not.toBe('')
      expect(c.meaning.endsWith('.'), code).toBe(true)
    }
  })

  it('never lets UNPROVEN read like a failure of the fix, or MITIGATED like a full proof', () => {
    expect(verdictCopy.UNPROVEN.meaning).toMatch(/no claim either way/i)
    expect(verdictCopy.MITIGATED.headline).toMatch(/cause unconfirmed/i)
    expect(verdictCopy.GUILTY.meaning).toMatch(/must not ship/i)
  })
})

describe('provenance labels (F-9)', () => {
  it('distinguishes live, recorded-real and scripted outputs', () => {
    expect(provenanceLabel('LIVE')).toEqual({ text: 'LIVE · model call', caution: false })
    expect(provenanceLabel('REPLAY', 'live-recorded').text).toMatch(/real model run/)
    expect(provenanceLabel('RECORDED').text).toMatch(/^RECORDED/)
    const scripted = provenanceLabel('REPLAY', 'hand-authored')
    expect(scripted.text).toMatch(/REPLAY.*not model output/)
    expect(scripted.caution).toBe(true)
  })

  it('treats a replay with no recorded origin as unverified, never as real', () => {
    const unknown = provenanceLabel('REPLAY')
    expect(unknown.caution).toBe(true)
    expect(unknown.text).toMatch(/unverified/)
  })
})
