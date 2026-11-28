"""Detective output rules for machine-runnable causal experiments."""

from __future__ import annotations

from typing import Any

from agents.contracts_gen.agent_io import DetectiveResponse
from agents.prosecutor import SemanticOutputError

ALLOWED_OVERRIDE_KEYS = {"path", "headers", "body"}


def validate_detective_experiments(response: DetectiveResponse) -> None:
    for hypothesis in response.hypotheses:
        override: Any = hypothesis.experiment.request_override
        if not isinstance(override, dict) or not override:
            raise SemanticOutputError(
                f"Hypothesis {hypothesis.id} must include a non-empty experiment.request_override."
            )
        unknown_keys = set(override) - ALLOWED_OVERRIDE_KEYS
        if unknown_keys:
            raise SemanticOutputError(
                f"Hypothesis {hypothesis.id} request_override contains unknown keys."
            )
        if "path" in override and (
            not isinstance(override["path"], str) or not override["path"].startswith("/")
        ):
            raise SemanticOutputError(
                f"Hypothesis {hypothesis.id} request_override path must be an absolute path."
            )
        if "headers" in override and (
            not isinstance(override["headers"], dict)
            or any(not isinstance(value, str) for value in override["headers"].values())
        ):
            raise SemanticOutputError(
                f"Hypothesis {hypothesis.id} request_override headers must map names to strings."
            )
