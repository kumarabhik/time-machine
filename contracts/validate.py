"""Validate every contract in contracts/.

Run from the repo root:
    uv run --no-project --with jsonschema --with pyyaml --with openapi-spec-validator python contracts/validate.py

Checks:
  1. Each JSON schema is itself a valid draft 2020-12 schema.
  2. openapi.yaml is a valid OpenAPI 3.0 document.
  3. Every business contract validates against contract.schema.json, plus semantic rules
     (unique rule ids, last rule is `otherwise`, referenced fields exist, input_schema is valid).
  4. Every example validates against its schema.
  5. Known-bad documents are rejected (negative tests).
Exit code 0 only if everything passes.
"""

from __future__ import annotations

import copy
import json
import sys
from pathlib import Path
from typing import Any, Callable

import yaml
from jsonschema import Draft202012Validator
from jsonschema.exceptions import SchemaError
from openapi_spec_validator import validate as validate_openapi

ROOT = Path(__file__).resolve().parent
failures: list[str] = []
passes = 0


def check(name: str, fn: Callable[[], None]) -> None:
    global passes
    try:
        fn()
    except Exception as exc:  # noqa: BLE001 — report every failure, keep going
        failures.append(f"FAIL {name}: {exc}")
        print(f"FAIL {name}: {exc}")
    else:
        passes += 1
        print(f"ok   {name}")


def load_json(rel: str) -> Any:
    return json.loads((ROOT / rel).read_text(encoding="utf-8"))


def load_yaml(rel: str) -> Any:
    return yaml.safe_load((ROOT / rel).read_text(encoding="utf-8"))


def validator(schema: dict[str, Any]) -> Draft202012Validator:
    return Draft202012Validator(schema, format_checker=Draft202012Validator.FORMAT_CHECKER)


def assert_valid(schema: dict[str, Any], doc: Any) -> None:
    errors = sorted(validator(schema).iter_errors(doc), key=lambda e: list(e.path))
    if errors:
        e = errors[0]
        raise AssertionError(f"{len(errors)} error(s); first at /{'/'.join(map(str, e.path))}: {e.message}")


def assert_invalid(schema: dict[str, Any], doc: Any) -> None:
    if validator(schema).is_valid(doc):
        raise AssertionError("document was accepted but must be rejected")


# ---------- 1. JSON schemas are valid ----------
SCHEMAS = {
    "manifest": "manifest.schema.json",
    "agent_io": "agent-io.schema.json",
    "verdict": "verdict.schema.json",
    "contract": "business/contract.schema.json",
    "service": "service.schema.json",
    "case_suite": "case-suite.schema.json",
}
REPO = ROOT.parent
loaded: dict[str, dict[str, Any]] = {}
for key, rel in SCHEMAS.items():
    def _check_schema(rel: str = rel, key: str = key) -> None:
        schema = load_json(rel)
        try:
            Draft202012Validator.check_schema(schema)
        except SchemaError as exc:
            raise AssertionError(exc.message) from exc
        loaded[key] = schema
    check(f"schema is valid: {rel}", _check_schema)

# ---------- 2. OpenAPI ----------
check("openapi.yaml is valid OpenAPI 3.0", lambda: validate_openapi(load_yaml("openapi.yaml")))

# ---------- 3. Business contracts ----------
PREDICATES_NEEDING_SCHEMA_FIELD = {"field_invalid"}


def check_contract(rel: str) -> None:
    doc = load_yaml(rel)
    assert_valid(loaded["contract"], doc)
    Draft202012Validator.check_schema(doc["input_schema"])
    ids = [r["id"] for r in doc["rules"]]
    if len(ids) != len(set(ids)):
        raise AssertionError(f"duplicate rule ids: {ids}")
    if list(doc["rules"][-1]["when"]) != ["otherwise"]:
        raise AssertionError("last rule must be `otherwise`")
    if sum(1 for r in doc["rules"] if "otherwise" in r["when"]) != 1:
        raise AssertionError("exactly one `otherwise` rule is allowed")
    props = set(doc["input_schema"].get("properties", {}))
    for rule in doc["rules"]:
        for pred, value in rule["when"].items():
            if pred in PREDICATES_NEEDING_SCHEMA_FIELD and value not in props:
                raise AssertionError(f"rule {rule['id']}: field {value!r} not in input_schema")
        for table in rule["expect"]["row_effects"]:
            if table not in doc["inspected_tables"]:
                raise AssertionError(f"rule {rule['id']}: table {table!r} not in inspected_tables")
        if rule["expect"]["allowed_status"][0] >= 400 and "error_code" not in rule["expect"]:
            raise AssertionError(f"rule {rule['id']}: error responses must declare error_code")
    if set(doc.get("field_order", [])) != props:
        raise AssertionError(f"field_order {doc.get('field_order')} must list exactly the input fields {sorted(props)}")


for path in sorted((ROOT / "business").glob("*.yaml")):
    rel = path.relative_to(ROOT).as_posix()
    check(f"business contract: {rel}", lambda rel=rel: check_contract(rel))

# ---------- 3b. Service registrations and their case suites ----------
MIN_HOLDOUTS_PER_ROUTE = 5  # design doc §33.5


def check_suite_against_contract(suite_rel: str, contract_rel: str, route: str, visibility: str) -> int:
    suite = json.loads((REPO / suite_rel).read_text(encoding="utf-8"))
    assert_valid(loaded["case_suite"], suite)
    contract = yaml.safe_load((REPO / contract_rel).read_text(encoding="utf-8"))
    if suite["route"] != route or contract["route"] != route:
        raise AssertionError(f"route mismatch: suite {suite['route']!r}, contract {contract['route']!r}, service {route!r}")
    if suite["visibility"] != visibility:
        raise AssertionError(f"visibility is {suite['visibility']!r}, expected {visibility!r}")
    if suite["contract_version"] != contract["contract_version"]:
        raise AssertionError("suite written for a different contract_version")
    rules = {r["id"]: r for r in contract["rules"]}
    ids = [c["case_id"] for c in suite["cases"]]
    if len(ids) != len(set(ids)):
        raise AssertionError(f"duplicate case ids: {ids}")
    for case in suite["cases"]:
        rule = rules.get(case["contract_rule"])
        if rule is None:
            raise AssertionError(f"{case['case_id']}: unknown contract rule {case['contract_rule']!r}")
        exp, rexp = case["expect"], rule["expect"]
        if not set(exp["allowed_status"]) <= set(rexp["allowed_status"]):
            raise AssertionError(f"{case['case_id']}: allowed_status {exp['allowed_status']} not within rule {rexp['allowed_status']}")
        if exp.get("error_code") != rexp.get("error_code"):
            raise AssertionError(f"{case['case_id']}: error_code {exp.get('error_code')!r} != rule {rexp.get('error_code')!r}")
        if "outbound_calls" in exp and exp["outbound_calls"] != sum(rexp["outbound_calls"].values()):
            raise AssertionError(f"{case['case_id']}: outbound_calls {exp['outbound_calls']} != rule total {sum(rexp['outbound_calls'].values())}")
        for table, effect in exp.get("row_effects", {}).items():
            rule_effect = rexp["row_effects"].get(table, {})
            if effect in ("unchanged", "no_insert") and rule_effect.get("inserted", 0) > 0:
                raise AssertionError(f"{case['case_id']}: {table} {effect!r} contradicts rule inserting rows")
            if effect == "insert_one" and rule_effect.get("inserted") != 1:
                raise AssertionError(f"{case['case_id']}: {table} insert_one contradicts rule {rule_effect}")
    return len(suite["cases"])


def check_service(rel: str) -> None:
    svc = yaml.safe_load((REPO / rel).read_text(encoding="utf-8"))
    assert_valid(loaded["service"], svc)
    for path in [svc["database"]["fixture"]] + [p for r in svc["routes"] for p in (r["contract"], r["protected_suite"], r["holdouts"])]:
        if not (REPO / path).is_file():
            raise AssertionError(f"referenced file missing: {path}")
    for r in svc["routes"]:
        check_suite_against_contract(r["protected_suite"], r["contract"], r["route"], "protected")
        holdouts = check_suite_against_contract(r["holdouts"], r["contract"], r["route"], "holdout")
        if holdouts < MIN_HOLDOUTS_PER_ROUTE:
            raise AssertionError(f"{r['route']}: {holdouts} holdouts, need at least {MIN_HOLDOUTS_PER_ROUTE}")
        contract = yaml.safe_load((REPO / r["contract"]).read_text(encoding="utf-8"))
        if set(contract["inspected_tables"]) - set(svc["database"]["inspected_tables"]):
            raise AssertionError(f"{r['route']}: contract inspects tables the service does not declare")


if {"service", "case_suite"} <= loaded.keys():
    for path in sorted((REPO / "demo" / "services").glob("*.yaml")):
        rel = path.relative_to(REPO).as_posix()
        check(f"service + suites: {rel}", lambda rel=rel: check_service(rel))

    # DEC-048 (ERR-038): a reused sandbox waits out the app driver's idle re-check after each DB
    # swap. The demo declares it; a bad value is refused (a service that omits it restarts per case).
    demo_service = yaml.safe_load((REPO / "demo" / "services" / "payment-service.yaml").read_text(encoding="utf-8"))

    def demo_declares_idle_recheck() -> None:
        if demo_service["database"].get("idle_recheck_ms") != 1000:
            raise AssertionError("payment-service must declare database.idle_recheck_ms: 1000 (pgx v5.13 pings after 1 s idle)")

    check("payment-service declares database.idle_recheck_ms (DEC-048)", demo_declares_idle_recheck)
    for bad in (0, -1, "1000", 60001):
        def refused(bad: Any = bad) -> None:
            doc = copy.deepcopy(demo_service)
            doc["database"]["idle_recheck_ms"] = bad
            assert_invalid(loaded["service"], doc)
        check(f"service with idle_recheck_ms={bad!r} is rejected (DEC-048)", refused)

    # DEC-058: a route may declare the human-written setup that recreates the state its captured
    # request needs (the refund route: a fully refunded payment, §33.11). The demo registration is
    # human-owned, so these checks inject the setup the user is asked to approve.
    refund_setup = {
        "steps": [
            {"step_id": "setup_pay", "request": {"method": "POST", "path": "/api/payments", "headers": {"Content-Type": "application/json"},
                                                 "body": {"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 1}},
             "save": {"payment_id": "/payment_id"}},
            {"step_id": "setup_refund", "request": {"method": "POST", "path": "/api/payments/${payment_id}/refund",
                                                    "headers": {"Content-Type": "application/json"}, "body": {"amount": 1000}}},
        ],
        "path_params": {"id": "payment_id"},
    }

    def with_setup(fn: Callable[[Any], None]) -> Any:
        doc = copy.deepcopy(demo_service)
        route = [r for r in doc["routes"] if r["route"] == "POST /api/payments/{id}/refund"][0]
        route.setdefault("setup", copy.deepcopy(refund_setup))
        fn(route["setup"])
        return doc

    check("refund route with setup steps validates (DEC-058)",
          lambda: assert_valid(loaded["service"], with_setup(lambda s: None)))

    for name, fn in {
        "a setup step id without the setup_ prefix": lambda s: s["steps"][0].__setitem__("step_id", "pay"),
        "a save pointer that is not a JSON pointer": lambda s: s["steps"][0].__setitem__("save", {"payment_id": "payment_id"}),
        "a relative setup path": lambda s: s["steps"][0]["request"].__setitem__("path", "api/payments"),
        "a path parameter bound to a bad name": lambda s: s.__setitem__("path_params", {"id": "1bad"}),
        "an unknown setup key": lambda s: s.__setitem__("expect", {"status": 201}),
        "no steps": lambda s: s.__setitem__("steps", []),
        "an unknown method": lambda s: s["steps"][0]["request"].__setitem__("method", "TRACE"),
    }.items():
        def refused_setup(fn: Callable[[Any], None] = fn) -> None:
            assert_invalid(loaded["service"], with_setup(fn))
        check(f"service with {name} is rejected (DEC-058)", refused_setup)

# ---------- 4. Examples ----------
if {"manifest", "agent_io", "verdict"} <= loaded.keys():
    manifest_example = load_json("examples/manifest.zero-installments.json")
    verdict_example = load_json("examples/verdict.proven.json")
    agent_examples = load_json("examples/agent-io.examples.json")

    detective_request = {
        "role": "detective",
        "meta": {
            "investigation_id": "inv_001", "prompt_version": "detective/v1", "policy_version": "v1",
            "llm_mode": "replay", "replay_key": "sha256:" + "a" * 64,
            "idempotency_key": "inv_001:detective:1", "deadline_ms": 20000,
        },
        "incident_summary": "HTTP 500 on POST /api/payments after deploy_102",
        "evidence": [{"id": "E001", "kind": "error", "content": "runtime.Error: integer divide by zero"}],
    }
    check("example detective request validates", lambda: assert_valid(loaded["agent_io"], detective_request))
    check("example manifest validates", lambda: assert_valid(loaded["manifest"], manifest_example))
    check("example verdict validates", lambda: assert_valid(loaded["verdict"], verdict_example))
    for ex in agent_examples:
        check(f"example {ex['role']} response validates",
              lambda ex=ex: assert_valid(loaded["agent_io"], ex))
    reused = {"error_code": "IDEMPOTENCY_KEY_REUSED", "message": "same key, different request body"}
    check("AgentError IDEMPOTENCY_KEY_REUSED validates (DEC-033)",
          lambda: assert_valid(loaded["agent_io"], reused))

    # A09 (DEC-041, DEC-052): the budget counts provider requests. The worker sends an allowance,
    # the service reports what it used, and running out is its own error code.
    allowance_request = copy.deepcopy(detective_request)
    allowance_request["meta"]["max_provider_requests"] = 6
    check("request with max_provider_requests 6 validates (DEC-041)",
          lambda: assert_valid(loaded["agent_io"], allowance_request))
    check("request without max_provider_requests still validates (DEC-052: absent means 6)",
          lambda: assert_valid(loaded["agent_io"], detective_request))
    used_response = copy.deepcopy(agent_examples[0])
    used_response["meta"]["provider_requests"] = 0
    check("response with provider_requests 0 validates (a replay hit, DEC-041)",
          lambda: assert_valid(loaded["agent_io"], used_response))
    cap_reached = {"error_code": "PROVIDER_REQUEST_CAP_REACHED", "message": "allowance of 2 provider requests used"}
    check("AgentError PROVIDER_REQUEST_CAP_REACHED validates (DEC-041)",
          lambda: assert_valid(loaded["agent_io"], cap_reached))

    # DEC-060 (ERR-050, Codex C-DEC-006): the Prosecutor request may carry the route's setup steps
    # so its cases create the state they act on.
    prosecutor_request = {
        "role": "prosecutor",
        "meta": copy.deepcopy(detective_request["meta"]),
        "contract_yaml": "rules: []",
        "captured_request": {"method": "POST", "path": "/api/payments/${payment_id}/refund"},
        "baseline_summary": "HTTP 500", "candidate_diff": "--- a/x\n+++ b/x",
    }
    prosecutor_request["meta"]["prompt_version"] = "prosecutor/v3"
    route_setup = {"steps": [
        {"step_id": "setup_pay", "request": {"method": "POST", "path": "/api/payments", "headers": {"Content-Type": "application/json"},
                                             "body": {"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 1}},
         "save": {"payment_id": "/payment_id"}},
        {"step_id": "setup_refund", "request": {"method": "POST", "path": "/api/payments/${payment_id}/refund", "body": {"amount": 1000}}},
    ]}
    check("prosecutor request without route_setup validates (absent when the route declares none)",
          lambda: assert_valid(loaded["agent_io"], prosecutor_request))
    with_route_setup = copy.deepcopy(prosecutor_request)
    with_route_setup["route_setup"] = copy.deepcopy(route_setup)
    check("prosecutor request with route_setup validates (DEC-060)",
          lambda: assert_valid(loaded["agent_io"], with_route_setup))
    route_setup_refusals: dict[str, Callable[[dict[str, Any]], None]] = {
        "a setup step id without the setup_ prefix": lambda s: s["steps"][0].__setitem__("step_id", "pay"),
        "a relative setup path": lambda s: s["steps"][0]["request"].__setitem__("path", "api/payments"),
        "an unknown route_setup key": lambda s: s.__setitem__("path_params", {"id": "payment_id"}),
        "no setup steps": lambda s: s.__setitem__("steps", []),
        "a bad setup method": lambda s: s["steps"][0]["request"].__setitem__("method", "TRACE"),
        "a bad save pointer": lambda s: s["steps"][0].__setitem__("save", {"payment_id": "payment_id"}),
        "an unknown setup step key": lambda s: s["steps"][0].__setitem__("expect", {"status": 201}),
    }
    for name, fn in route_setup_refusals.items():
        def refused_route_setup(fn: Callable[[dict[str, Any]], None] = fn) -> None:
            bad = copy.deepcopy(with_route_setup)
            fn(bad["route_setup"])
            assert_invalid(loaded["agent_io"], bad)
        check(f"prosecutor request with {name} is rejected (DEC-060)", refused_route_setup)
    # RQ-12 (DEC-046): the stored verdict document carries the scope sentence and the certificate
    # that GET /report and /certificate.pdf read, so the whole stored document validates.
    certificate_example = {
        "investigation_id": verdict_example["investigation_id"],
        "verdict": verdict_example["verdict"],
        "policy_name": "full",
        "scope": "payment-service POST /api/payments, policy full",
        "baseline_match": "MATCHED",
        "fidelity": "APPROXIMATE",
        "contract_checks": {"business_contract": "PASS"},
        "counts": verdict_example["counts"],
        "production_deployment": "not performed",
        "hashes": {"manifest_hash": verdict_example["hashes"]["manifest_hash"]},
        "issued_at": verdict_example["issued_at"],
    }
    stored_verdict = {**verdict_example, "scope": certificate_example["scope"], "certificate": certificate_example}
    check("verdict with scope and certificate validates (RQ-12)",
          lambda: assert_valid(loaded["verdict"], stored_verdict))

    # J10 (DEC-039, design §35.3): the certificate states what 3 repeats can detect and the seed
    # of repeat 3's case order. The seed is a decimal string: a uint64 does not fit a JSON number
    # that every reader decodes exactly.
    repeat_policy = {
        "repeats": 3,
        "detects_failure_rate_at_least": 0.632,
        "confidence": 0.95,
        "independence_assumed": True,
        "case_order": "rotated per repeat",
        "shuffle_seed": "18446744073709551615",
        "statement": "3 repeats detect a failure that happens in at least 63.2% of runs, at 95% confidence. Rarer flakes can be missed.",
    }
    with_policy = copy.deepcopy(stored_verdict)
    with_policy["certificate"]["repeat_policy"] = repeat_policy
    check("certificate with repeat_policy validates (J10, DEC-039)",
          lambda: assert_valid(loaded["verdict"], with_policy))

    # ---------- 5. Negative tests ----------
    def mutated(doc: Any, fn: Callable[[Any], None]) -> Any:
        out = copy.deepcopy(doc)
        fn(out)
        return out

    negatives: list[tuple[str, dict[str, Any], Any]] = [
        ("manifest without input_status is rejected", loaded["manifest"],
         mutated(manifest_example, lambda d: d.pop("input_status"))),
        ("manifest with a short commit sha is rejected", loaded["manifest"],
         mutated(manifest_example, lambda d: d["source"].__setitem__("commit_sha", "b7f293c"))),
        ("manifest with live secrets profile is rejected", loaded["manifest"],
         mutated(manifest_example, lambda d: d["configuration"].__setitem__("secrets_profile", "production"))),
        ("manifest with network enabled is rejected", loaded["manifest"],
         mutated(manifest_example, lambda d: d["execution_policy"].__setitem__("network", "bridge"))),
        ("manifest with 2 repeats per case is rejected", loaded["manifest"],
         mutated(manifest_example, lambda d: d["execution_policy"].__setitem__("repeats_per_case", 2))),
        ("verdict with unknown check state is rejected", loaded["verdict"],
         mutated(verdict_example, lambda d: d["checks"]["baseline_matched"].__setitem__("state", "SKIPPED"))),
        ("verdict with unknown check name is rejected", loaded["verdict"],
         mutated(verdict_example, lambda d: d["checks"].__setitem__("vibes_ok", {"state": "PASS"}))),
        # RQ-12 (DEC-046): the two new keys are typed, and nothing else may be added.
        ("verdict with a non-string scope is rejected", loaded["verdict"],
         mutated(stored_verdict, lambda d: d.__setitem__("scope", 42))),
        ("verdict whose certificate claims a production deployment is rejected", loaded["verdict"],
         mutated(stored_verdict, lambda d: d["certificate"].__setitem__("production_deployment", "performed"))),
        ("verdict with a certificate missing its scope is rejected", loaded["verdict"],
         mutated(stored_verdict, lambda d: d["certificate"].pop("scope"))),
        ("verdict with an unknown top-level key is still rejected", loaded["verdict"],
         mutated(stored_verdict, lambda d: d.__setitem__("narrative", "trust me"))),
        # J10: the repeat policy is typed and closed.
        ("repeat_policy with a numeric shuffle_seed is rejected", loaded["verdict"],
         mutated(with_policy, lambda d: d["certificate"]["repeat_policy"].__setitem__("shuffle_seed", 42))),
        ("repeat_policy without its statement is rejected", loaded["verdict"],
         mutated(with_policy, lambda d: d["certificate"]["repeat_policy"].pop("statement"))),
        ("repeat_policy claiming a detection rate above 1 is rejected", loaded["verdict"],
         mutated(with_policy, lambda d: d["certificate"]["repeat_policy"].__setitem__("detects_failure_rate_at_least", 1.5))),
        ("repeat_policy with an unknown case order is rejected", loaded["verdict"],
         mutated(with_policy, lambda d: d["certificate"]["repeat_policy"].__setitem__("case_order", "random"))),
        ("repeat_policy with an unknown key is rejected", loaded["verdict"],
         mutated(with_policy, lambda d: d["certificate"]["repeat_policy"].__setitem__("race_detector", True))),
        ("agent cannot claim EXPERIMENTALLY_SUPPORTED", loaded["agent_io"],
         mutated(agent_examples[0], lambda d: d["hypotheses"][0].__setitem__("status", "EXPERIMENTALLY_SUPPORTED"))),
        ("hypothesis without evidence is rejected", loaded["agent_io"],
         mutated(agent_examples[0], lambda d: d["hypotheses"][0].__setitem__("evidence", []))),
        ("defense with no edits is rejected", loaded["agent_io"],
         mutated(agent_examples[1], lambda d: d.__setitem__("edits", []))),
        ("prosecutor case without no_panic is rejected", loaded["agent_io"],
         mutated(agent_examples[2], lambda d: d["cases"][0]["expect"].pop("no_panic"))),
        ("prosecutor with fewer than 3 cases is rejected", loaded["agent_io"],
         mutated(agent_examples[2], lambda d: d.__setitem__("cases", d["cases"][:2]))),
        # F-9: replayed output must say where it came from.
        ("REPLAY response without recording is rejected", loaded["agent_io"],
         mutated(agent_examples[0], lambda d: d["meta"].pop("recording"))),
        ("recording with unknown origin is rejected", loaded["agent_io"],
         mutated(agent_examples[0], lambda d: d["meta"]["recording"].__setitem__("origin", "probably-real"))),
        # F-14: every agent call carries an idempotency key and a deadline.
        ("request without idempotency_key is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].pop("idempotency_key"))),
        ("request without deadline_ms is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].pop("deadline_ms"))),
        ("request with zero deadline is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("deadline_ms", 0))),
        # DEC-033 / ERR-031: prompt versions name the prompt file, <role>/v<n>.
        ("request with prompt_version 'detective-v1' is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("prompt_version", "detective-v1"))),
        ("request with a prompt_version for an unknown role is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("prompt_version", "judge/v1"))),
        # DEC-033: a Prosecutor case names the contract rule it targets (validated against it).
        ("prosecutor case without contract_rule is rejected", loaded["agent_io"],
         mutated(agent_examples[2], lambda d: d["cases"][0].pop("contract_rule"))),
        # DEC-033: Prosecutor ids stay P<n>; human suite ids PT/PR/H/HR are not Prosecutor ids.
        ("prosecutor case with a protected-suite id is rejected", loaded["agent_io"],
         mutated(agent_examples[2], lambda d: d["cases"][0].__setitem__("case_id", "PT1"))),
        # A09 (DEC-041): the allowance is 1 to 6 provider requests; the reported count is >= 0.
        ("request with max_provider_requests 0 is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("max_provider_requests", 0))),
        ("request with max_provider_requests 7 is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("max_provider_requests", 7))),
        ("request with a string max_provider_requests is rejected", loaded["agent_io"],
         mutated(detective_request, lambda d: d["meta"].__setitem__("max_provider_requests", "2"))),
        ("response with negative provider_requests is rejected", loaded["agent_io"],
         mutated(agent_examples[0], lambda d: d["meta"].__setitem__("provider_requests", -1))),
        ("AgentError with an unknown code is still rejected", loaded["agent_io"],
         {"error_code": "BUDGET_FEELS_LOW", "message": "x"}),
    ]
    for name, schema, doc in negatives:
        check(name, lambda schema=schema, doc=doc: assert_invalid(schema, doc))

# ---------- DemoStatus (DEC-063): numeric bounds and closed shape ----------
demo_status = load_yaml("openapi.yaml")["components"]["schemas"]["DemoStatus"]
guest_status = {"mode": "replay", "guest": True, "kill_switch": False, "runs_per_hour": 3,
                "runs_left_this_hour": 0, "active_runs": 0, "max_active_runs": 1}
admin_status = {k: v for k, v in guest_status.items() if k != "runs_left_this_hour"}
check("DemoStatus for a guest validates (boundary values 0 and 1)", lambda: assert_valid(demo_status, guest_status))
check("DemoStatus for an admin without runs_left_this_hour validates", lambda: assert_valid(demo_status, admin_status))
for name, doc in [
    ("DemoStatus with runs_per_hour 0 is rejected", {**guest_status, "runs_per_hour": 0}),
    ("DemoStatus with runs_left_this_hour -1 is rejected", {**guest_status, "runs_left_this_hour": -1}),
    ("DemoStatus with active_runs -1 is rejected", {**guest_status, "active_runs": -1}),
    ("DemoStatus with max_active_runs 0 is rejected", {**guest_status, "max_active_runs": 0}),
    ("DemoStatus with a non-integer runs_per_hour is rejected", {**guest_status, "runs_per_hour": 2.5}),
    ("DemoStatus with a string kill_switch is rejected", {**guest_status, "kill_switch": "false"}),
    ("DemoStatus with an unknown mode is rejected", {**guest_status, "mode": "recorded"}),
    ("DemoStatus with the old rate_limit_per_minute field is rejected", {**guest_status, "rate_limit_per_minute": 60}),
    ("DemoStatus without kill_switch is rejected", {k: v for k, v in guest_status.items() if k != "kill_switch"}),
]:
    check(name, lambda doc=doc: assert_invalid(demo_status, doc))

# ---------- Branches (P2-01, DEC-067): bounded, closed shapes ----------
schemas = load_yaml("openapi.yaml")["components"]["schemas"]
create_branch = {**schemas["CreateBranchRequest"], "$defs": {}}
create_branch["properties"] = {**create_branch["properties"], "request_override": schemas["RequestOverride"]}
commit_branch = {"kind": "COMMIT", "label": "x", "commit_sha": "a" * 40}
override_branch = {"kind": "REQUEST_OVERRIDE", "label": "y" * 80, "request_override": {"body": {"installments": 1}}}
check("CreateBranchRequest COMMIT validates (label 1 char)", lambda: assert_valid(create_branch, commit_branch))
check("CreateBranchRequest REQUEST_OVERRIDE validates (label 80 chars)", lambda: assert_valid(create_branch, override_branch))
for name, doc in [
    ("CreateBranchRequest with an empty label is rejected", {**commit_branch, "label": ""}),
    ("CreateBranchRequest with an 81-char label is rejected", {**commit_branch, "label": "z" * 81}),
    ("CreateBranchRequest with a short commit_sha is rejected", {**commit_branch, "commit_sha": "a" * 39}),
    ("CreateBranchRequest with an upper-case commit_sha is rejected", {**commit_branch, "commit_sha": "A" * 40}),
    ("CreateBranchRequest with an unknown kind is rejected", {**commit_branch, "kind": "CONFIG"}),
    ("CreateBranchRequest with an unknown field is rejected", {**commit_branch, "parent": "baseline"}),
    ("CreateBranchRequest with an empty request_override is rejected", {**override_branch, "request_override": {}}),
    ("CreateBranchRequest with a relative override path is rejected", {**override_branch, "request_override": {"path": "api/x"}}),
    ("CreateBranchRequest with an unknown override field is rejected", {**override_branch, "request_override": {"method": "GET"}}),
    ("CreateBranchRequest without a label is rejected", {k: v for k, v in commit_branch.items() if k != "label"}),
]:
    check(name, lambda doc=doc: assert_invalid(create_branch, doc))

# ---------- Reproduction trials (P2-08): bounded run count, closed shapes, k of n ----------
start_trial = schemas["StartReproductionTrialRequest"]
check("StartReproductionTrialRequest with 2 and with 10 runs validates", lambda: (assert_valid(start_trial, {"runs": 2}), assert_valid(start_trial, {"runs": 10})))
check("StartReproductionTrialRequest without runs validates (default 5)", lambda: assert_valid(start_trial, {}))
for name, doc in [
    ("StartReproductionTrialRequest with 1 run is rejected", {"runs": 1}),
    ("StartReproductionTrialRequest with 11 runs is rejected", {"runs": 11}),
    ("StartReproductionTrialRequest with an unknown field is rejected", {"runs": 3, "commit_sha": "a" * 40}),
]:
    check(name, lambda doc=doc: assert_invalid(start_trial, doc))
rate = schemas["ReproductionRate"]
good_rate = {"reproduced": 0, "observed": 7, "lower": 0, "upper": 0.41, "confidence": 0.95, "method": "clopper-pearson"}
check("ReproductionRate 0 of 7 validates", lambda: assert_valid(rate, good_rate))
for name, doc in [
    ("ReproductionRate with 0 observed runs is rejected (no rate without an observation)", {**good_rate, "observed": 0}),
    ("ReproductionRate with an upper bound above 1 is rejected", {**good_rate, "upper": 1.2}),
    ("ReproductionRate at 90% confidence is rejected", {**good_rate, "confidence": 0.9}),
    ("ReproductionRate without its method is rejected", {k: v for k, v in good_rate.items() if k != "method"}),
]:
    check(name, lambda doc=doc: assert_invalid(rate, doc))
# ---------- Access control (P2-21): closed shapes ----------
member_update = schemas["MemberUpdate"]
check("MemberUpdate developer with the PR grant validates", lambda: assert_valid(member_update, {"role": "developer", "can_create_pr": True}))
for name, doc in [
    ("MemberUpdate with an unknown role is rejected", {"role": "owner"}),
    ("MemberUpdate without a role is rejected", {"can_create_pr": True}),
    ("MemberUpdate with a string PR grant is rejected", {"role": "viewer", "can_create_pr": "yes"}),
    ("MemberUpdate with an unknown field is rejected", {"role": "viewer", "organization_id": "org_x"}),
]:
    check(name, lambda doc=doc: assert_invalid(member_update, doc))
me = schemas["Me"]
check("Me for a guest without a role validates", lambda: assert_valid(me, {"token_kind": "guest", "project_id": "p", "organization_id": "o", "permissions": ["view", "start_investigation"], "can_create_pr": False}))
check("Me with an unknown permission is rejected", lambda: assert_invalid(me, {"token_kind": "user", "project_id": "p", "organization_id": "o", "permissions": ["delete_everything"], "can_create_pr": False}))
check("Me with a repeated permission is rejected", lambda: assert_invalid(me, {"token_kind": "user", "project_id": "p", "organization_id": "o", "permissions": ["view", "view"], "can_create_pr": False}))

print(f"\n{passes} passed, {len(failures)} failed")
sys.exit(1 if failures else 0)
