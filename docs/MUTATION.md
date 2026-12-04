# Mutation testing of the Prosecutor's tests (P2-09, design §28.4)

The Prosecutor writes adversarial cases. This report measures how strong those cases are: it makes small, known faults ("mutants") in the code of a PROVEN patch and checks which suite fails each one.

It is a report about the tests. It never changes a verdict, a certificate or the investigation, and the Judge does not use it.

## What a run does

`POST /investigations/{id}/mutation-runs` (permission `start_investigation`; `{"max_mutants": 1..6}`, default 6) is allowed only when the investigation's latest verdict is PROVEN and that attempt has an applied patch. It queues one side job (`mutation_test`). The job:

1. Re-applies the stored patch and refuses to run unless the tree hash is the stored one (the same check as the verify stage).
2. Runs the **visible cases** once on the unmutated patched code, the **baseline**: the replay case, the protected suite and the Prosecutor's accepted cases, each three times on a fresh database clone, as for a verdict. The sealed holdouts are never run. If the baseline does not pass every visible case, no mutant runs and no rate is reported.
3. Derives up to `max_mutants` mutants from the Go files the Defense may edit (the patch's allowlist), taking files the patch changed first. Operators: `+`/`-` (ARITHMETIC), `<`/`<=` and `>`/`>=` (BOUNDARY), `==`/`!=` (EQUALITY), `&&`/`||` (LOGICAL), and negating an `if` condition (NEGATE_CONDITION). Only inside function bodies; string concatenation with a literal, test files and other languages are skipped. The choice is spread evenly over a fixed source order, so the same patch gives the same mutants.
4. Runs the visible cases against each mutant, one at a time, in the same sandbox as a verdict.

## Outcomes

| Outcome | Meaning |
|---|---|
| `KILLED` | at least one visible case failed on the mutant (`killed_by` names the suites: `replay`, `protected`, `adversarial` = the Prosecutor's) |
| `SURVIVED` | every visible case passed on the mutant |
| `BUILD_ERROR` | the mutant does not compile; it says nothing about the tests |
| `INCONCLUSIVE` | no case failed cleanly, but one ended ERROR, MISSING or disagreed with itself across repeats |
| `NOT_RUN` | the baseline failed, the sandbox admission limit stopped the run, or the 15-minute budget ran out |

Only killed and survived mutants count (`evaluated`). The summary gives k of n with an exact 95% interval, and the same count for the replay and protected suites alone, so the Prosecutor's added value is visible: `killed_only_by_prosecutor` is the number of mutants that no other suite failed.

## Limits (read these)

- A survivor may be an **equivalent mutant**: code that behaves like the original. A survivor is a lead to read, not proof that a test is weak, and the report never says so.
- The mutants are a small sample of simple faults (at most 6 per run, 3 runs per investigation), not all possible faults. A run takes about 90 seconds per mutant plus the baseline.
- Only Go files are mutated. Only the visible cases run, so a mutant that only the sealed holdouts would catch counts as a survivor here.
- A run whose job spends its attempts without a result shows `FAILED` with the job's last error and does not block the next run.

## Where

`backend/internal/mutation` (operators, summary, run service, migration 0014), `backend/internal/trial/mutation.go` (the job), `backend/internal/httpapi/mutation_runs.go`, `frontend/src/features/mutation/` (the "Test strength" panel on the verdict page).
