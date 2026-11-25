---
inclusion: always
---

# Testing rules (design doc §22.4, §32.10, §33.19)

- Never weaken, skip or delete a test to make it pass. Never edit `demo/protected-tests/`, `demo/holdouts/`, `tests/golden/` expectations or `contracts/business/` without the user's approval.
- Judge, verification, patch-policy and state-machine code is written test-first.
- Any change to the Judge must keep the golden suite (G1–G10 and the J-tests) green.
- Tests are deterministic: injected clock, seeded RNG, no real network, fresh DB per test.
- Property invariants:
  - dedup never double counts
  - identical canonical manifest → identical hash
  - illegal state transitions are rejected
  - a stale fencing token is rejected
  - normalization makes runs with different IDs equal
  - missing evidence never yields PROVEN
  - rejected edits leave the tree unchanged
- Warden chaos suite C1–C6: infinite loop, memory bomb, fork bomb, internet call, zombie, SIGTERM.
- Report results exactly ("14 passed, 2 failed" plus output). Never "should pass".
