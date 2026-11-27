# Design: patch-court-trial

Implements `requirements.md` (R1 to R9) for J01, J02, J03, J04, J05, J09 and X01.
Sources: design doc v3.1 §28, §32.5, §32.8, §32.10, §33.2 to §33.5, §33.15, §33.19, §34.3. Boundary: `docs/WORK_SPLIT.md`, section "The interface between the two halves".

## 1. Rules this design follows

1. **Existing types only across the boundary.** Everything Kiro reads from the other half is one of the Go types or JSON schemas listed in `docs/WORK_SPLIT.md` (section 3 lists them, and section 4 lists the few extra existing APIs a worker handler cannot avoid).
2. **New types carry no invented fields.** Every field of a new Kiro-owned type has a "Source" column entry: a JSON schema, a database column or an existing Go type. Where a source is missing, the gap is a request in `docs/KIRO_STATUS.md` (section 12).
3. **No dependency changes.** `gopkg.in/yaml.v3` and `github.com/santhosh-tekuri/jsonschema/v6` are already in `backend/go.mod`. Property tests use `testing/quick`. No file outside Kiro's paths is edited.
4. **Contracts are not changed.** Verdicts, events, cases and manifests are used as `contracts/` defines them.

## 2. Packages

```text
backend/internal/judge/    pure: contract + case model, run evaluation, checks, verdict document   (J04, X01)
backend/internal/patch/    search/replace applier, path policy, tree hash, literal warning          (J01)
backend/internal/trial/    case validation, execution with repeats, budget, trial job stages        (J02, J03, J09, J05)
```

Dependencies point inward: `trial` imports `judge` and `patch`; `judge` and `patch` import neither `trial` nor each other. `judge` imports only data types (`replayengine`, `inspector`, `mockrec`, `runnerapi`, `sandbox`, `replay`) and calls none of their functions that do I/O. `trial` does not import `stages` (it would be a cycle, since `stages` registers the trial handler).

## 3. Existing types used across the boundary (from `docs/WORK_SPLIT.md`)

| Existing type or file | Used for |
|---|---|
| `(*replayengine.Engine).ReplayScenario(ctx, reg, commitSHA, overlay, runID, generation, Scenario)` → `ScenarioOutcome` | Every candidate run (R4.2). `overlay` is the patch applier's output. Pass `Scenario.Investigation` for admission and `Scenario.Mocks` for strict mocks. |
| `replayengine.Scenario`, `Step`, `ScenarioOutcome`, `StepOutcome`, `Last()`, `Incomplete` | Input and result of a run. `Last()` is the step that expectations apply to. `Incomplete != ""` means MISSING evidence (R5.7). |
| `ScenarioOutcome.Signature`, `replay.Match(expected, observed)` | The baseline status is read from the stored `replay_results` row, which the reproduce stage already wrote with `replay.Match`. The trial does not re-match the baseline. |
| `StepOutcome.Observation` (`runnerapi.Observation`: `Transport`, `Status`, `Body`, `LatencyMS`, `AppEvents`) | HTTP status, error code, response fields. `AppEvents` is read only to add a failure (R5.8). |
| `StepOutcome.DB` (`*replayengine.DBObservation{Before, After inspector.Snapshot; Diff inspector.Diff}`), `Diff.Table(name)`, `TableDiff.Unchanged()`, `Inserted`, `Updated`, `Deleted`, `ColumnChange.IntDelta()` | Row effects and invariants (R5.3, R5.4, R5.6). |
| `StepOutcome.Mocks`, `ScenarioOutcome.Mocks` (`*mockrec.Recording`: `Counts`, `OK()`, `Calls`, `Unconsumed`) | Outbound calls (R5.5). |
| `ScenarioOutcome.Host` (`sandbox.HostReport`: `OOMKilled`, `ExitCode`, `Samples`, ...) and `ScenarioOutcome.AppState` (`sandbox.ContainerState`: `Running`, `OOMKilled`, `ExitCode`) | `no_panic`, `infrastructure_healthy`. `Host.Samples == 0` means resource checks are MISSING. Sampled peaks are never used for a verdict. |
| `sandbox.Admission`, `sandbox.ErrAdmission` | A budget stop, never evidence against a patch (R4.6, R7.6). |
| `sandbox.ErrInfra`, `inspector.ErrInspect`, `inspector.ErrIncomparable` | "Infrastructure, no verdict" (R1 FC-03, R4.7). |
| `sandbox.BuildSpec.Overlay` (`map[string][]byte`) and `sandbox.PatchHash(overlay)` | The patch applier's output shape; the patch hash. |
| `investigation.Transition`, `Move`, `AppendEvent`, `State` constants, `Cancel`, `ErrConflict` | State changes and progress events, inside `worker.Result.Write` only. |
| `contracts/manifest.schema.json`, `manifest.Manifest`, `collector.Store` | The pinned inputs: `Source.CommitSHA`, `Source.EditablePaths`, `Scenario`, `ExpectedFailure`, `Dependencies`, `Determinism`, `Contract`, `TestSets`, `ExecutionPolicy`, `Fidelity`. The trial never writes a manifest (K-DEC-002). |

## 4. Other existing APIs a handler cannot avoid (beyond the WORK_SPLIT table)

The trial is a `worker.Handler`, so it also uses these. They are existing, built and tested; the list is explicit so Claude Code can object.

| Existing API | Why |
|---|---|
| `worker.Handler`, `worker.Result{Write}`, `worker.Permanent`, `queue.Lease`, `queue.Enqueue`, `queue.NewJob{StageID, Payload}` | The handler shape named in WORK_SPLIT ("Where the trial plugs in"), and the next-stage job. |
| `agentclient.Client.Do(ctx, agentclient.Call)`, `agentclient.IsUnavailableRecording`, `*agentclient.ServiceError`, `agentkey.Model` | The only caller of the agent service (WORK_SPLIT "agent service boundary"). Same call shape as `stages.Analyze`. |
| `investigation.LatestManifest(ctx, pool, projectID, id)` (`ManifestRow.Hash`, `Content`) | The pinned manifest and its hash for the verdict. |
| `project.Registration` (`Routes`, `Dependencies`, `EditablePaths`, `AlwaysBlocked`, `Database`) | Contract, suite and holdout paths per route; the allow and deny lists. |
| `repository.ReadFile(ctx, dir, sha, path)` | Base-commit file contents for the applier and for `editable_files`. |
| `storage.NewID`, `storage.StableID`, `storage.Digest`, `storage.CanonicalDigest`, `manifest.Canonical`, `manifest.Hash` | IDs and hashes. |

## 5. New types (Kiro-owned)

### 5.1 `judge`

```go
package judge

type CheckState string // the zero value ("") is read as MISSING; an unknown value is read as ERROR (R1 FC-08)
const (
    Pass    CheckState = "PASS"
    Fail    CheckState = "FAIL"
    Missing CheckState = "MISSING"
    Errored CheckState = "ERROR"
)

type CheckName string // exactly the 12 values of verdict.schema.json#/$defs/CheckName
type Check struct { State CheckState; Detail string; EvidenceIDs []string }

type Policy struct {
    PolicyID, Version string
    Name              string      // "full" | "visible-only"
    RequiredChecks    []CheckName // fixed by Name (FC-13), never supplied by a caller
}
func PolicyFor(holdoutsAvailable bool, id, version string) Policy

type Suite string // "replay" | "protected" | "adversarial" | "holdout"  (test_executions.suite)

type Run struct { Suite Suite; CaseID string; Repeat int; Outcome replayengine.ScenarioOutcome }
type Input struct { /* see table below */ }
func Evaluate(in Input) Result // pure
type Result struct { Verdict Verdict; Checks map[CheckName]Check; Cases []CaseResult; Feedback []string; NondeterministicCases []string }
```

Sources for the model types (hand-written mirrors, DEC-007; each is validated against its schema in tests):

| Go type | Source of its fields |
|---|---|
| `Contract`, `Rule`, `Predicate`, `RuleExpect`, `RowEffect` | `contracts/business/contract.schema.json` (`route`, `contract_version`, `input_schema`, `field_order`, `inspected_tables`, `rules[]{id, when, expect{allowed_status, error_code, row_effects, outbound_calls, response_fields}}`, `invariants`). `ParseContract([]byte)` decodes with `yaml.v3` `KnownFields(true)`. |
| `Case`, `CaseStep`, `Expect` | `contracts/case-suite.schema.json#/$defs/Case` and `agent-io.schema.json#/$defs/ProsecutorCase` (`case_id`, `intent`, `contract_rule`, `steps[]{request{method, path, headers, body, raw_body}, save}`, `expect{allowed_status, error_code, no_panic, row_effects, outbound_calls, required_fields}`). |
| `Verdict` document | `contracts/verdict.schema.json` field for field: `verdict_id`, `investigation_id`, `patch_id`, `attempt_number`, `verdict`, `policy`, `checks`, `dimensions`, `hashes`, `counts`, `forbidden_edits`, `literal_warnings`, `feedback_for_defense`, `ledger_entry_ids`, `issued_at`. |
| `CaseResult` | `contracts/openapi.yaml#/components/schemas/CaseExecution` (`case_id`, `repeat_no`, `outcome_class`, `state`, `failures`) plus `suite`. |

`Input` (every field is a plain value, so tests build it by hand):

| Field | Source |
|---|---|
| `InvestigationID`, `AttemptNumber`, `PatchID` | `investigations.id`; `patches.attempt_number`, `patches.id` (attempt 0 = no candidate) |
| `VerdictID`, `IssuedAt` | injected (`storage.NewID("ver")`, clock), so `Evaluate` stays pure |
| `Policy` | `PolicyFor(manifest.TestSets.HoldoutHash != nil, ...)` |
| `Reproduction string` | `replay_results.reproduction_status` of the baseline run |
| `Fidelity string`, `AllowApproximate bool` | `manifest.Fidelity`; `investigations.allow_approximate` |
| `Pins` (`Contract`, `Protected`, `Holdout`, `Fixture` as `bool`) | true only if the file's `storage.Digest` equals `manifest.Contract.ContractHash`, `TestSets.ProtectedSuiteHash`, `TestSets.HoldoutHash`, `Database.FixtureDigest`. The zero value is "not verified" (ERROR). |
| `Contract *Contract` | `ParseContract` of the route's contract file; nil means no contract (FC-12) |
| `Cases []Case` with `Suite` | protected suite, accepted Prosecutor cases, holdouts, plus the original failing scenario from `manifest.Scenario` |
| `Adequacy Adequacy{Accepted, Valid, Invalid, Varied, Rejected int}` | computed by the trial (R3.6) |
| `Runs []Run` | the `ScenarioOutcome`s, three per case |
| `Patch PatchFacts{Violations, ForbiddenEdits, LiteralWarnings []string; BuildError string; TreeHash, PatchHash string}` | `patch.Result`; trusted-build error (A-5) |
| `Hypotheses []string` | `hypotheses.status` values for the investigation (R5.13) |
| `StopReason string` ("", "BUDGET" or "DEADLINE"; FC-06: `Evaluate` then returns NOT_EVALUATED and never GUILTY), `HumanDecision string`, `InfraFailed bool`, `Retried bool` | `investigations.human_decision`; infra error seen; `queue.Lease.Attempts > 1` |
| `Hashes{Manifest, Contract, TestSet, ImageDigest}` | `ManifestRow.Hash`; `manifest.Contract.ContractHash`; the frozen set hash (R3.8); `sandbox.Image` of the candidate build (`ScenarioOutcome.Image.Tag`) |

`PatchFacts.BuildError` is only filled once Claude Code provides a typed build error (request RQ-3). Until then it stays empty and the build error surfaces as `sandbox.ErrInfra`.

### 5.2 `patch`

```go
package patch

type Edit struct { Path, Search, Replace string }       // agent-io.schema.json#/$defs/Edit
type Policy struct { Editable, AlwaysBlocked []string } // manifest Source.EditablePaths; Registration.AlwaysBlocked
type Files interface { Read(path string) ([]byte, error); Has(path string) bool } // injected; repository-backed in prod
type Result struct {
    Overlay      map[string][]byte
    TreeHash     string // verdict hashes.tree_hash
    PatchHash    string // "sha256:" + sandbox.PatchHash(Overlay) (verdict hashes.patch_hash)
    Violations   []string
    Warnings     []string // literal warnings, never a verdict
}
func Apply(base string, p Policy, files Files, edits []Edit, captured Request) (Result, error)
```

### 5.3 `trial`

```go
package trial

const Job = "trial" // equals stages.JobTrial; trial cannot import stages
type Stage string   // "defense" | "prosecute" | "verify"; stored in jobs.stage_id

type Deps struct {
    Pool *pgxpool.Pool; Engine *replayengine.Engine; Regs []project.Registration; RepoRoot string
    Agents Agents      // same fields as stages.AgentConfig: Client, LLMMode, Model, PromptVersions, PolicyVersion, Deadline
    Clock  func() time.Time; Caps Caps
}
func (d *Deps) Handler() worker.Handler // dispatches on lease.StageID

type Caps struct { AgentCalls, PatchAttempts, AdversarialCases, CausalExperiments int; Investigation time.Duration }
```

`Caps` values: `TM_MAX_AGENT_CALLS` (12), `TM_MAX_PATCH_ATTEMPTS` (3), `TM_INVESTIGATION_TIMEOUT_SECONDS` (480 since DEC-049; was 300) from `.env.example`; 8 adversarial cases and 3 causal experiments from design §33.15.

## 6. J04: the Judge (`judge`)

### 6.1 Deriving each check (R5)

| Check | PASS when | FAIL when | MISSING when | ERROR when |
|---|---|---|---|---|
| `baseline_matched` | `Reproduction == MATCHED` | MISMATCHED | AMBIGUOUS, NOT_ATTEMPTED, empty | unknown value |
| `context_sufficient` | fidelity HIGH, or APPROXIMATE and `AllowApproximate` | | FORENSIC, or APPROXIMATE without approval | `Pins.Fixture` false |
| `patch_policy` | `Violations` empty | any violation | | |
| `business_contract` | the original failing scenario passes all 3 repeats against the contract | any repeat fails; `BuildError` set | `Contract == nil` | `Pins.Contract` false; unknown predicate |
| `protected_suite` | every protected case passes in all repeats | any case fails | no protected case ran | `Pins.Protected` false |
| `adversarial_sufficient` | `Adequacy` meets R3.6 | | otherwise | |
| `adversarial_suite` | every accepted case passes in all repeats | any case fails | none ran | |
| `holdout_suite` | every holdout passes in all repeats | any holdout fails | none ran | `Pins.Holdout` false |
| `observations_trusted` | every run has a step, `Incomplete == ""`, `DB`, `Mocks` and `Host.Samples > 0` | | any of those absent (until request RQ-2 is done, `Mocks` is nil, so nothing can be PROVEN: fail closed) | |
| `infrastructure_healthy` | no infra error, no admission stop, every required run completed | | | `InfraFailed` |
| `deterministic_repeats` | all repeats of every case agree | | | any case disagrees (A-3) |
| `cause_experimentally_supported` | a hypothesis is EXPERIMENTALLY_SUPPORTED | | otherwise (never FAIL) | |

A case run is evaluated by `EvaluateRun(contract, case, run) CaseResult`:

1. Choose the contract rule: the case's `contract_rule` must equal the rule the predicates select. `malformed_json`: `raw_body` (or the body) is not valid JSON. `field_invalid` and `installments_exceed_amount`: decided with `input_schema` through `jsonschema/v6` (same validator as `contracts/validate.py`, review F-10) and `field_order`. `entity_missing`, `customer_closed`, `currency_mismatch`, `insufficient_funds`, `idempotency_*`, `already_fully_refunded`, `refund_exceeds_remaining`: decided from `StepOutcome.DB.Before` of the last step (a precondition check). A case whose precondition does not hold is ERROR, never FAIL, so a mislabeled case cannot convict (R5.1).
2. Evaluate, in this order, collecting every failure: status in `allowed_status`; `error.code` equals `error_code`; `response_fields`/`required_fields` present; per-table `row_effects` from `DB.Diff`; outbound counts from `Mocks.Counts`; named invariants; `no_panic` (R5.9).
3. Resolve `$request.<field>` from the resolved request body of the last step, `$path.<name>` from the operation template, `$payment.<column>` from `DB.Before` of the `payments` table, `$saved.<var>` from `StepOutcome.Saved`. Any other `$` expression is ERROR.
4. `state`: ERROR if a precondition or evidence is unusable; MISSING if evidence is absent; FAIL if any expectation failed; PASS otherwise. App-reported data may only add FAIL (R5.8).

Timeouts are decided per case after all repeats are in (K-DEC-004): every repeat `timeout`, `Host.Running`, not `OOMKilled`, `Host.Samples > 0` and `InfraFailed` false gives FAIL (the patch hangs a request); repeats that disagree make the case nondeterministic (A-3); any infrastructure sign (`InfraFailed`, OOM kill, zero samples, container not running) gives ERROR.

Outcome class of a run (for `CaseResult.outcome_class`) is derived by `judge.ClassOf(run)` from trusted fields only: `timeout` → `TIMEOUT`, OOM → `RESOURCE_KILLED`, not running → `PROCESS_CRASH`, `transport_failure` → `TRANSPORT_FAILURE`, otherwise `HTTP_<status>`. It never uses `AppEvents`, so it may differ from `ScenarioOutcome.Signature.OutcomeClass`, which exists for the baseline (DEC-018).

Named invariants (v1, payment-service domain, from `contracts/business/README.md`): `ledger_balanced` (inserted `ledger_entries` sum to 0 per `ref_type`+`ref_id`), `no_foreign_rows_changed` (every changed `accounts`, `payments`, `refunds` row belongs to the payer), `no_negative_balance` (`After` accounts), `installment_plan_sums_to_amount` (inserted `payments`), `refunds_not_exceeding_payment` (`After` refunds per payment).

### 6.2 Aggregating repeats and deciding

```text
Evaluate(in):
  checks := derive all 12 checks (6.1); a case's state across repeats = the common state, or "disagree"
  disagree anywhere            -> deterministic_repeats = ERROR, the case listed in NondeterministicCases
  if baseline_matched != PASS or context_sufficient != PASS        -> UNPROVEN   (FC-01)
  else if any required check == FAIL                               -> GUILTY     (FC-02)
  else if any required check absent, MISSING or ERROR              -> UNPROVEN   (FC-03, FC-09)
  else if cause_experimentally_supported == PASS                   -> PROVEN     (FC-04)
  else                                                             -> MITIGATED  (FC-05)
```

`CanProve(checks, required)` is the guard from design §33.2. `Evaluate` never reads `HumanDecision` except to copy it (FC-07). `feedback_for_defense` is built by `Feedback(result)` under R8.2 and R8.3: failing protected and adversarial cases by intent and failure text, holdouts as the single string `holdout failed`.

### 6.3 The verdict document

`Result.Verdict` is a `Verdict` struct that marshals to `verdict.schema.json`. `forbidden_edits` lists the paths of rejected edits, `literal_warnings` and `feedback_for_defense` come from `PatchFacts` and `Feedback`, and `ledger_entry_ids` stays empty until J08 exists. `judge.NewDocumentValidator(schemaJSON)` builds a validator from the bytes of `contracts/verdict.schema.json` (the trial reads the file, so the Judge does no I/O), and its `Marshal(v)` validates the JSON against the schema with `jsonschema/v6` before returning it, and returns an error otherwise (FC-11). The `dimensions` object is built from the input: `investigation_status` RUNNING (the trial moves the state afterwards), `reproduction_status`, `replay_fidelity`, `candidate_verdict` = the verdict, `causal_confidence` (R5.13), `infrastructure_status` (FAILED if `InfraFailed`, DEGRADED if `Retried`, else HEALTHY), `human_decision`. `counts.holdouts` carries totals only. `hashes.observation_hashes` is `storage.CanonicalDigest` of each run's judged observation (status, body, row diff, mock counts), sorted.

## 7. J01: the patch applier (`patch`)

`Apply` runs these steps and stops at the first violation (so a rejected patch is atomic, R2.4). Nothing is written to disk.

1. Reject an empty edit set.
2. For each edit, in order: reject absolute paths, `..` segments, backslashes and `Files.Has` false; reject paths matching `AlwaysBlocked` (checked first), then require a match in `Editable`. Glob matching supports `**` and `*` (path segments), because `always_blocked` uses `**/*_test.go` and `vendor/**` and `path.Match` has no `**`.
3. Read the file (or the already edited in-memory copy) and require `strings.Count(search) == 1`.
4. Replace. Parse the result with `go/parser`; a syntax error is a violation (R2.7).
5. Reject imports not present in `vendor/modules.txt` at the base commit (R2.6); reject an edit set that only changes comments (compare the `go/ast` with comments removed).
6. Build `Overlay` from the changed files. `TreeHash = sha256(base | "\n" | path " " sha256(content) ...)` over sorted paths (R2.8). `PatchHash = "sha256:" + sandbox.PatchHash(Overlay)`.
7. Literal warning: collect integer and string literals of the captured request body; walk the added lines' `go/ast` for binary comparisons that use them. The result is `Warnings` only (R2.9).

Symlinks (R2.3) need the git entry mode, and `DefenseRequest.editable_files` needs the list of files that match the allowlist. `repository.ReadFile` returns only one file's content, so production `Files` is built on `repository.Tree` once Claude Code adds it (request RQ-4). The applier itself depends only on the `Files` interface, so tasks 3.1 to 3.6 use a fake `Files` that reports modes, and only the production wiring in task 7 waits for RQ-4.

## 8. J02 and J03: cases, freezing, repeats (`trial`)

### 8.1 Validation and freezing (R3)

`ValidateCases(contract, captured, cases) (accepted, rejected []CaseVerdict, adequacy)`:

- schema: each case against `agent-io.schema.json#/$defs/ProsecutorCase`. `case-suite.schema.json` is not used for Prosecutor cases, because its `case_id` pattern is `^(PT|PR|H|HR)[0-9]+$` and does not admit `P3` (request RQ-9, informational).
- contract consistency: R3.2, R3.3 and R3.10 to R3.13. Two small exported helpers in `judge` serve it: `judge.StatelessConflict(contract, ruleID, request) string` (empty when the request can trigger the named rule: no earlier stateless rule preempts it, and a stateless named rule really matches) and `judge.AdequacyState(judge.Adequacy) CheckState` (the one place that holds the 3-per-branch, 6-in-total, at-most-8, half-varied rule; `Evaluate` uses it too). Stateful rules (closed customer, insufficient funds, idempotency, and so on) cannot be checked without a fixture, so only the contract fields are checked for them.
- varied: `varies = !(case last-step method, path and canonical body (`manifest.Canonical`) equal the manifest's failing step)`.
- Accepted and rejected cases are inserted into `prosecutor_tests` (`case_id`, `case_json`, `visibility = visible`, `status`, `reject_reason`, `contract_rule`). `UNIQUE (investigation_id, case_id)` makes the freeze safe against a second writer.
- `test_set_hash = storage.CanonicalDigest` of all rows sorted by `case_id`.
- the 8-case cap (DEC-043, design §35.7): validation runs on every case first and sets no limit. A second step, `selectBalanced`, then picks from the cases that passed: invalid-branch and valid-branch lists are each put in round-robin order across their rules (rules in order of first appearance, cases of a rule in received order); the two lists are taken alternately, invalid first; when one list is empty the other continues; stop at 8. Cases not picked become `rejected` with the reason `over_cap`. Rows keep their received positions, so `Validated.Cases` stays in received order. The hash covers each row's status and reason, so the selection is in the hash.

Sealed holdouts and the protected suite are read from `Registration.Routes[].Holdouts` and `ProtectedSuite`, digest-checked against the manifest (R5.10) and kept in memory. They are not copied to the database (R8.5). The loader returns a `trial.Sealed` value whose cases are reachable only through a method; it prints as "sealed" and refuses to marshal, so a log line or an event cannot carry a holdout by accident.

Freeze is atomic and first-wins: one transaction takes `pg_advisory_xact_lock` on the investigation, returns the stored rows if there are any, and otherwise inserts every row of the batch. The hash is computed from the stored rows (decoded JSON, so key order cannot change it). The stored `case_json` carries the trial's own `varies_from_capture` (R3.14); the branch of a stored case is derived from its rule at load time, so nothing outside `prosecutor_tests` has to be kept.

### 8.2 Execution (R4)

For each of the cases (original failing scenario `replay`, protected, accepted adversarial, holdout) and each repeat 1 to 3, `trial.runCase` builds a `replayengine.Scenario` and calls `Engine.ReplayScenario`:

- `runID = lease.JobID + "_" + lower(caseID) + "r" + repeat`. This matches `stages.jobRun` (`^job_[0-9a-f]{16}(_[a-z0-9]+)?$`), so `stages.RunActive` and the reaper treat it as the job's run. `generation = int(lease.Token)`.
- `Scenario.Investigation` is set (admission). `Scenario.ReplayEnv` has `FROZEN_TIME` and `RNG_SEED` from `manifest.Determinism`, as the baseline does. `Scenario.Mocks` is the manifest's dependency plan (request RQ-1, RQ-2).
- `Step.Request` is a `runnerapi.RequestSpec` with `TimeoutMS: 10000`, `WaitEventMS: 3000` and `RequestID` derived from the run ID, the values `stages` uses for the baseline.
- At most 2 runs execute at once (a buffered-channel semaphore of `sandbox.DefaultPerInvestigation` and a `sync.WaitGroup`; no new dependency). Results are stored by `(suite, case, repeat)`, so the output does not depend on completion order.
- A run that returns `ErrInfra`, `ErrInspect` or `ErrIncomparable` aborts the stage with that error. `ErrAdmission` or a context deadline ends the stage as a budget stop (R7.6).

Cost: with 6 protected, about 8 adversarial and 7 holdout cases plus the original scenario, one attempt is about 66 runs. At the measured 6 s per warm run on 2 sandboxes (RES-034) that is about 200 s of the 300 s investigation cap, so a third attempt will usually end in a budget stop. This is a known risk (review F-6). The lever that does not relax §33.6 is reusing one sandbox for independent cases and swapping only the database (request RQ-7).

## 9. J09: the budget (`trial`)

```go
type Budget struct { /* pool, lease, caps, clock */ }
func (b *Budget) Reserve(ctx, resource string, amount int, key string) (Reservation, error) // ErrBudget
func (r Reservation) Used(ctx) error; func (r Reservation) Uncertain(ctx) error; func (r Reservation) Release(ctx) error
func (b *Budget) Deadline(ctx, investigationID string) (time.Time, error)
var ErrBudget = errors.New("trial: budget exhausted") // carries the resource name
```

- Table: `budget_reservations` (`id`, `investigation_id`, `scope = 'investigation'`, `scope_key = investigation id`, `resource`, `amount`, `state`). Resources used: `agent_calls`, `patch_attempts`, `adversarial_cases`, `causal_experiments`. `wall_clock_seconds` is not reserved; the deadline is `investigations.started_at + Caps.Investigation`, checked with the injected clock and applied as a context deadline to every stage.
- `id = storage.StableID("bud", investigationID, resource, key)`. A retry of the same call uses the same `key`, hits the same row, and so cannot reserve twice (R7.4).
- One SQL statement does the work: it takes `pg_advisory_xact_lock(hashtext(scope_key || resource))`, checks that the job row still satisfies `id = $job AND fencing_token = $token AND worker_id = $worker AND status = 'RUNNING' AND lease_until > clock_timestamp()`, sums non-released reservations, and inserts only if `sum + amount <= cap` (R7.2). Zero rows inserted means either a lost lease (`queue.ErrLeaseLost`) or `ErrBudget`.
- This write happens **before** the model call and outside `worker.Result.Write`, because a reservation must survive a crash (design §33.9). It is the only write a trial stage makes outside the completion transaction (K-DEC-001).
- `Used`, `Uncertain`, `Release` update the same row with the same lease predicate. A stage that crashes after sending a call leaves `reserved`; the next attempt of the same stage reuses the row and the same idempotency key, and the agent service returns the stored result (agent-io contract).
- `causal_experiments` is only counted: the experiment stage runs the experiments (DEC-030). Until it records its use (request RQ-5), the trial reads the number of `CAUSAL_EXPERIMENT` rows in `sandbox_runs` for the investigation.

## 10. J05: the trial job (`trial`)

### 10.1 Stages and states

| Job (`type = trial`, `stage_id`) | Requires state | Does | Writes (inside `Result.Write`) | Next |
|---|---|---|---|---|
| (empty) or `defense` | GENERATING_PATCH | Reserve `patch_attempts` and `agent_calls`; read editable files; call the Defense; `patch.Apply` | `patches` row (`APPLIED` or `REJECTED_POLICY`), events `agent_message` and `patch`. A rejected patch also gets a GUILTY verdict from `judge.Evaluate` (patch_policy FAIL), then either another `defense` job or UNRESOLVED. | `prosecute` if no frozen set, else Move to VALIDATING and `verify` |
| `prosecute` | GENERATING_PATCH | Reserve `agent_calls`; call the Prosecutor with the candidate diff; validate and freeze (8.1) | `prosecutor_tests` rows, `agent_message` event, Move GENERATING_PATCH → VALIDATING | `verify` |
| `verify` | VALIDATING | Re-apply the stored edits (same tree hash or fail); run all cases (8.2); `judge.Evaluate` | `sandbox_runs` and `test_executions` rows, `verdicts` row and `verification_policies` row, `patches.status = VERIFIED`, investigation dimension columns, events `case_result`, `verdict`, `budget` | GUILTY with attempts left: Move VALIDATING → GENERATING_PATCH and `defense`. GUILTY on the last attempt: Move → UNRESOLVED. PROVEN, MITIGATED or UNPROVEN: Move → COMPLETED. |

All transitions use `investigation.Move`, which `investigation.CanTransition` already allows (`GeneratingPatch → Validating`, `Validating → GeneratingPatch | Completed | Unresolved`, `GeneratingPatch → Unresolved`). Every enqueue uses `queue.Enqueue` with `StageID` and an idempotency key `trial:<investigation>:<stage>:<attempt>`. The job that `stages.Experiment` enqueues has no `StageID` and starts attempt 1 at `defense`.

A wrong state at stage start is `worker.Permanent` (R6.3). A budget stop writes an `error` event naming the resource and Moves to UNRESOLVED (R7.5). A permanent agent error (`RECORDED_RESPONSE_UNAVAILABLE`, schema errors) is returned as `worker.Permanent`, as `stages.Analyze` does.

### 10.2 Events

Event types are from `InvestigationEvent.event_type`: `agent_message` (payload: role, summary, `recording` from the response, provenance LIVE or REPLAY), `patch` (attempt, status, tree hash, violations, warnings), `case_result` (suite, case, repeat, state, outcome class; holdouts by count only), `verdict` (the validated verdict document), `budget` (resource, used, cap). Provenance values are the contract's `Provenance` enum.

### 10.3 Persistence map

| Table | Written by | Columns taken from |
|---|---|---|
| `patches` | `defense`, `verify` | `attempt_number`, `parent_attempt_id`, `base_commit`, `edits`, `tree_hash`, `patch_hash`, `status`, `policy_violations`, `literal_warnings`, `provenance` (`LIVE`/`REPLAY` from the agent response) |
| `prosecutor_tests` | `prosecute` | 8.1 |
| `sandbox_runs` (`run_type = CANDIDATE`), `test_executions` | `verify` | `manifest_id`, `patch_id`, `generation`, `fencing_token`, `commit_sha`, `outcome`, `resource_usage` (host report); `suite`, `case_id`, `repeat_no`, `outcome_class`, `state`, `failures` |
| `verification_policies`, `verdicts` | `verify`, `defense` (rejected patch) | `id = storage.StableID("pol", name, version, contract_hash)`; verdict columns from the document; `UNIQUE (investigation_id, attempt_number)` |
| `investigations` | `verify` | `candidate_verdict`, `causal_confidence`, `infrastructure_status` |
| `budget_reservations` | `Budget` | section 9 |

### 10.4 Interfaces, wiring and interim parts (K-DEC-011)

```go
type Agents interface { Do(context.Context, agentclient.Call) (agentclient.Response, error) } // *agentclient.Client
type CaseRunner interface { Run(context.Context, RunRequest) ([]judge.Run, error) }          // J03: three fresh repeats per case
type RunRequest struct { Lease *queue.Lease; Reg project.Registration; Manifest manifest.Manifest; Commit string; Overlay map[string][]byte; Cases []judge.Case }

func New(Config) (*Deps, error)      // reads the three schemas under RepoRoot; wiring calls it once
func (d *Deps) Handler() worker.Handler
```

`Config` carries the pool, the registrations, `RepoRoot`, `Agents`, `AgentConfig` (LLM mode, model, prompt versions, policy version, deadline), `Runner`, `Files` (default: `patch.FromRepository`), `Clock`, `NewID` and `Caps`. The worker wires it as `handlers[stages.JobTrial] = trial.Handler()` and sets `TrialInstalled` (RQ-8). `trial` does not import `stages`. The baseline scenario builder and mock plan (`*stages.Deps`, RQ-1) are the case runner's dependency (J03), not the trial's: the trial turns the original failing scenario into a case (`R0`), and the runner turns every case into a replay.

Stage details that §10.1 leaves open:

- **Attempt number** = highest stored patch attempt + 1 (a retried `defense` job computes the same number, because nothing was committed).
- **Defense request**: `hypotheses` from the `hypotheses` table by rank, `editable_files` from `patch.EditableFiles` with contents, `feedback` from the previous verdict's `feedback_for_defense`. The replay key is `Call.Fields` plus the attempt.
- **Prosecutor request**: `contract_yaml` (the pinned contract text), `captured_request` (method, path, body of the failing step), `baseline_summary` (the expected strict signature in one line), `candidate_diff` (each edit as `-` and `+` lines under its path), `max_cases` 8, and the candidate's tree hash as `CandidateHash`. No holdout and no protected case is sent (R8.4).
- **Verdict assembly**: `judge.Input` from the investigation columns (`reproduction_status`, `replay_fidelity`, `human_decision`, `allow_approximate`), the manifest hash and pins, the frozen set (`Frozen.Validated`), the stored patch, the hypothesis statuses, `Retried` = lease attempts above 1. The stored document (the Judge document plus `scope` and `certificate`) is built and validated as a whole by `judge.DocumentValidator.MarshalStored` (DEC-046).
- **Interim, until J03**: the runner is injected. `sandbox_runs` and `test_executions` rows belong to the runner (spec task 5.5); `verify` writes the verdict, the policy, `case_result` events and the investigation columns.
- **Interim, until J09**: only the attempt cap and the investigation deadline are enforced (R6.16).
## 11. Errors and what they become

| Situation | Result |
|---|---|
| `ErrInfra`, `ErrInspect`, `ErrIncomparable` | stage returns the error; worker retries; final failure FAILED with `infra:` reason; no verdict |
| `ErrAdmission`, context deadline, `ErrBudget` | budget stop: UNRESOLVED, no verdict for the interrupted attempt |
| `RECORDED_RESPONSE_UNAVAILABLE`, invalid or wrong agent response | `worker.Permanent` |
| Lost lease | `queue.ErrLeaseLost`: everything discarded by the worker |
| Cancel won the race | completion returns `investigation.ErrConflict`: results void |
| Digest mismatch of contract, suite, holdout, fixture | nothing executed from that file; dependent check ERROR; UNPROVEN |
| Applier violation | `patch_policy` FAIL; GUILTY; next attempt with the reason as feedback |

## 12. Requests to Claude Code (also in `docs/KIRO_STATUS.md`)

| ID | Request | Why | Blocks |
|---|---|---|---|
| RQ-1 | Export the baseline scenario builder and mock-plan loader from `stages` (`Deps.scenario`, `Deps.mockPlan`), or move them to an importable package | The trial must build the original scenario and mocks exactly as the baseline did | task 7 |
| RQ-2 | The collector links `demo/fixtures/mocks/payment_gateway-ok-v1.json` into `manifest.Dependencies` (RES-046 follow-up) | Today `Dependencies` is empty, so a candidate's valid path returns 502 and nothing can be PROVEN | task 7 |
| RQ-3 | A typed error from `Docker.EnsureImage` for "the candidate does not compile", distinct from `sandbox.ErrInfra` | A-5: a compile error is GUILTY, not infrastructure | task 7 (optional) |
| RQ-4 | `repository.Tree(ctx, dir, sha)` returning path, git mode and size | Symlink refusal (R2.3) and the list of editable files for `DefenseRequest.editable_files` | task 3 production wiring, task 7 |
| RQ-5 | The analyze and experiment stages record their agent call and experiments in `budget_reservations` through `trial.Budget` | The 12-call and 3-experiment caps are global (R7.1) | task 6 |
| RQ-6 | Names of the token and spend cap settings, and the price source for spend | R7.8: no contract defines them | none (recording only) |
| RQ-7 | A way to run independent cases on one sandbox and swap only the database (RES-034 lever) | Review F-6: one attempt is about 200 s | none (performance) |
| RQ-8 | Register `trial.Handler` under `stages.JobTrial`, set `TrialInstalled`, and construct `trial.Deps` in `cmd/worker` | WORK_SPLIT: Kiro does not edit `stages` or `worker` | task 7 |
| RQ-9 | Informational: `case-suite.schema.json` `case_id` pattern rejects `P3` | Prosecutor cases are validated through agent-io instead | none |
| RQ-10 | `agentclient.Do` keys Defense and Prosecutor calls only by `Evidence`, yet `DefenseRequest` and `ProsecutorRequest` have no `evidence` field. Their content (hypotheses, files, feedback, contract, diff) is not in the replay key. | Review F-7 and design §33.14: the key must hash content, or two different requests can hit one recording | task 7 |

K-DEC-001 (reservations written outside the completion transaction, with the lease predicate) and K-DEC-002 (the trial never writes a manifest; the case-set hash lives in the verdict) are recorded in `docs/KIRO_STATUS.md`.

## 13. Testing strategy

| Layer | Tests | Task |
|---|---|---|
| Judge | `golden_test.go`: G1 to G10 and the J rows of the traceability table, one test each, names cite the row (`TestGolden_G7_...`, `TestJ_J08_...`). `TestFailClosed_FC_nn` for each rule without a row. Property tests with `testing/quick` and a fixed seed: missing evidence never yields PROVEN, a human decision never changes a verdict, an unknown check state never passes. | 1, 2 |
| Patch | Table tests for every violation, atomicity (tree unchanged after any rejection), tree-hash determinism, `**` glob cases (`payment/x_test.go` blocked although `payment/*.go` matches), literal warning on G5. | 3 |
| Cases | Table tests: each rejection reason, adequacy boundaries (2/3/6/8, 50% varied), freeze idempotence, hash stability. | 4 |
| Repeats | Fake `ReplayScenario` (an interface the trial owns, with the engine as its production implementation): 3 runs per case, a clone per run, NONDETERMINISTIC, infra error aborts, admission stop. | 5 |
| Budget | Real tm-db: cap never exceeded under 20 concurrent reservers, stale fencing token rejected, retry reuses the row, uncertain stays counted. | 6 |
| Trial | Real tm-db, fake agent service (as `stages` tests do) and fake replay: full GUILTY, GUILTY, PROVEN story; UNPROVEN ends the loop; budget stop; cancel race; permanent agent error. | 7 |

The Judge changes must keep the golden suite green (`.kiro/steering/testing.md`). Results are reported as exact counts.
