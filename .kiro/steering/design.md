---
inclusion: fileMatch
fileMatchPattern: "frontend/**"
---

# Courtroom UI design (design doc §17, §28.6)

- v1 screens: Docket, Timeline, Courtroom (live trial over SSE), Split Timeline, Verdict + Case Report, Feasibility, Counterfactual (3 timelines).
- Direction: dark gothic courtroom. Parchment evidence cards, candlelight amber for the active stage, red seal for GUILTY, ghost icon for an unreproduced failure.
- Typography: serif display face for verdicts; mono face for code and evidence IDs.
- Accessibility: every status has an **icon and a word**, never color alone. Keyboard navigation, accessible labels, visible focus. `prefers-reduced-motion` turns off flicker and the gavel animation.
- Always design empty, loading and error states.
- Provenance label on every agent message: **REPLAY**, **RECORDED** or **LIVE**. Sped-up footage is labeled.
- Observations and interpretations are styled differently.
- API types come from `contracts/openapi.yaml`. The UI runs on recorded fixtures first, then on the live API. Never present hardcoded success as real.
