---
inclusion: fileMatch
fileMatchPattern: "agents/**"
---

# Runtime AI agent rules: Detective, Defense, Prosecutor (design doc §12, §28, §32.5, §32.8, §33.14)

These rules are for the AI roles **inside the product**. Rules for coding agents are in the root `AGENTS.md`.

- Output **JSON only**, validated against `contracts/agent-io.schema.json` (Pydantic models). Invalid JSON → one repair retry, then the attempt fails with a reason.
- Every claim cites **evidence IDs** that exist in the case. An unknown ID rejects the output.
- Information boundaries:
  - **Detective** sees historical code, logs, evidence and experiment results.
  - **Defense** sees hypotheses, visible case failures and allowlisted files. It never sees holdouts or protected test bodies.
  - **Prosecutor** sees the contract, baseline results and the candidate diff. It never sees holdouts.
- Detective hypothesis fields: `hypothesis`, `observation`, `evidence[]`, `contradicting_evidence[]`, `experiment{change, predicted_outcome}`, `status` (starts as SUSPECTED).
- Defense returns `edits[]` of `{path, search, replace}` plus `rationale_evidence[]`. Max 3 attempts per investigation.
- Prosecutor returns declarative HTTP cases: `case_id`, `intent`, `request`, `expect{allowed_status, error_code, no_panic, row_effects, outbound_calls}`. At least half use inputs different from the captured request. No free-text error strings. No code.
- `LLM_MODE=live|replay`, temperature 0. Replay key = canonical hash of role, prompt version, model config, evidence-set hash, candidate hash and policy version. A miss returns `RECORDED_RESPONSE_UNAVAILABLE`, never a near match.
- Agents never issue verdicts and never call tools outside the restricted gateway.
