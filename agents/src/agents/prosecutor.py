"""Contract-aware validation for generated Prosecutor cases."""

from __future__ import annotations

import os
from pathlib import Path
from typing import Any

import yaml
from jsonschema import Draft202012Validator

from agents.contracts_gen.agent_io import ProsecutorRequest, ProsecutorResponse


class SemanticOutputError(ValueError):
    """A schema-valid agent response violates a role-specific rule."""


class ProsecutorValidator:
    def __init__(self, case_suite_schema_path: Path | None = None) -> None:
        if case_suite_schema_path is None:
            configured_dir = os.environ.get("TM_CONTRACTS_DIR")
            contracts_dir = (
                Path(configured_dir)
                if configured_dir
                else Path(__file__).resolve().parents[3] / "contracts"
            )
            case_suite_schema_path = contracts_dir / "case-suite.schema.json"
        try:
            self._case_schema = yaml.safe_load(case_suite_schema_path.read_text(encoding="utf-8"))
        except (OSError, yaml.YAMLError) as exc:
            raise RuntimeError("Unable to load contracts/case-suite.schema.json") from exc
        if not isinstance(self._case_schema, dict):
            raise RuntimeError("Case suite schema must be a JSON object")
        Draft202012Validator.check_schema(self._case_schema)
        self._validator = Draft202012Validator(self._case_schema)

    def validate(self, request: ProsecutorRequest, response: ProsecutorResponse) -> None:
        try:
            contract = yaml.safe_load(request.contract_yaml)
        except yaml.YAMLError as exc:
            raise SemanticOutputError("Business contract is invalid YAML.") from exc
        if not isinstance(contract, dict) or not isinstance(contract.get("rules"), list):
            raise SemanticOutputError("Business contract has no rules list.")

        rules: dict[str, dict[str, Any]] = {}
        for rule in contract["rules"]:
            if isinstance(rule, dict) and isinstance(rule.get("id"), str):
                rules[rule["id"]] = rule
        if len(response.cases) < 3:
            raise SemanticOutputError("Prosecutor must provide at least three cases.")

        suite_cases: list[dict[str, Any]] = []
        varied = 0
        for case in response.cases:
            case_dict = case.model_dump(mode="json", exclude_none=True)
            actual_varies = self._case_varies(case_dict, request.captured_request)
            if actual_varies:
                varied += 1
            self._validate_contract_expectations(case_dict, rules, contract)

            # Agent cases use the contract's P<n> IDs; static CaseSuite fixtures use
            # PT<n>/PR<n>/H<n>/HR<n>. Adapt only the ID while checking shared shape.
            suite_case = {
                key: value for key, value in case_dict.items() if key != "varies_from_capture"
            }
            case_id = suite_case.get("case_id")
            if isinstance(case_id, str) and case_id.startswith("P") and case_id[1:].isdigit():
                suite_case["case_id"] = f"PT{case_id[1:]}"
            suite_cases.append(suite_case)

        if varied * 2 < len(response.cases):
            raise SemanticOutputError("At least half of Prosecutor cases must vary from capture.")

        suite = {
            "suite": "prosecutor-visible",
            "route": contract.get("route", ""),
            "visibility": "protected",
            "contract_version": contract.get("contract_version"),
            "cases": suite_cases,
        }
        errors = sorted(self._validator.iter_errors(suite), key=lambda error: list(error.path))
        if errors:
            first = errors[0]
            location = ".".join(str(part) for part in first.path) or "suite"
            raise SemanticOutputError(f"Case suite schema rejected {location}: {first.message}")

    @staticmethod
    def _case_varies(case: dict[str, Any], captured: dict[str, Any]) -> bool:
        captured_projection = ProsecutorValidator._request_projection(captured)
        steps = case.get("steps", [])
        return any(
            isinstance(step, dict)
            and isinstance(step.get("request"), dict)
            and ProsecutorValidator._request_projection(step["request"]) != captured_projection
            for step in steps
        )

    @staticmethod
    def _request_projection(request: dict[str, Any]) -> dict[str, Any]:
        headers = request.get("headers")
        normalized_headers = (
            {str(key).lower(): value for key, value in headers.items()}
            if isinstance(headers, dict)
            else {}
        )
        return {
            "method": request.get("method"),
            "path": request.get("path"),
            "headers": normalized_headers,
            "body": request.get("body"),
            "raw_body": request.get("raw_body"),
        }

    @staticmethod
    def _validate_contract_expectations(
        case: dict[str, Any], rules: dict[str, dict[str, Any]], contract: dict[str, Any]
    ) -> None:
        rule_id = case.get("contract_rule")
        rule = rules.get(rule_id) if isinstance(rule_id, str) else None
        if rule is None:
            raise SemanticOutputError(f"Unknown contract rule {rule_id!r}.")
        expected = rule.get("expect")
        if not isinstance(expected, dict):
            raise SemanticOutputError(f"Contract rule {rule_id!r} has no expectations.")
        case_expect = case.get("expect")
        if not isinstance(case_expect, dict):
            raise SemanticOutputError("Case expectations must be an object.")

        allowed_status = expected.get("allowed_status")
        if not isinstance(allowed_status, list) or not set(case_expect["allowed_status"]).issubset(
            set(allowed_status)
        ):
            raise SemanticOutputError("Case status expectations exceed the business contract.")
        if "error_code" in case_expect and case_expect.get("error_code") != expected.get(
            "error_code"
        ):
            raise SemanticOutputError("Case error_code is not allowed by the business contract.")

        response_fields = set(expected.get("response_fields", []))
        required_fields = set(case_expect.get("required_fields", []))
        if not required_fields.issubset(response_fields):
            raise SemanticOutputError("Case required_fields exceed the business contract.")

        inspected = set(contract.get("inspected_tables", []))
        row_effects = case_expect.get("row_effects", {})
        if not isinstance(row_effects, dict) or not set(row_effects).issubset(inspected):
            raise SemanticOutputError("Case row_effects include a table outside the contract.")
        for table, effect in row_effects.items():
            expected_row_effects = expected.get("row_effects", {})
            if not isinstance(expected_row_effects, dict):
                raise SemanticOutputError("Contract row_effects must be an object.")
            expected_effect = expected_row_effects.get(table)
            if effect == "per_contract":
                if expected_effect is None:
                    raise SemanticOutputError(f"Contract does not define row effects for {table}.")
                continue
            if not isinstance(expected_effect, dict):
                raise SemanticOutputError(f"Contract does not define row effects for {table}.")
            if expected_effect.get("unchanged") is True and effect not in {
                "unchanged",
                "no_insert",
            }:
                raise SemanticOutputError(f"Contract requires {table} to remain unchanged.")
            if expected_effect.get("inserted") == 1 and effect != "insert_one":
                raise SemanticOutputError(f"Contract requires one {table} insert.")

        if "outbound_calls" in case_expect:
            outbound = expected.get("outbound_calls")
            if not isinstance(outbound, dict):
                raise SemanticOutputError("Contract does not define outbound call expectations.")
            if case_expect["outbound_calls"] != sum(outbound.values()):
                raise SemanticOutputError("Case outbound_calls differ from the business contract.")
