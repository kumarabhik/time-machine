"""Provider interface and deterministic fake used until a provider is selected."""

from __future__ import annotations

from typing import Any, Protocol

from agents.contracts_gen.agent_io import (
    DefenseRequest,
    DetectiveRequest,
    ProsecutorRequest,
)

AgentRequest = DetectiveRequest | DefenseRequest | ProsecutorRequest


class Provider(Protocol):
    """Generate an output and optionally repair it after schema feedback."""

    async def generate(self, request: AgentRequest) -> object: ...

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object: ...


class FakeProvider:
    """A no-network provider that returns schema-valid placeholder role outputs."""

    async def generate(self, request: AgentRequest) -> object:
        return self._response(request)

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        del invalid_output, validation_error
        return self._response(request)

    @staticmethod
    def _response(request: AgentRequest) -> dict[str, Any]:
        common: dict[str, Any] = {
            "role": request.role,
            "meta": {
                "provenance": "LIVE",
                "replay_key": request.meta.replay_key,
                "model": "fake",
            },
        }
        if isinstance(request, DetectiveRequest):
            evidence_id = request.evidence[0].id
            common["hypotheses"] = [
                {
                    "id": "H1",
                    "hypothesis": "Inspect the captured failure path.",
                    "observation": "The request contains evidence to investigate.",
                    "evidence": [evidence_id],
                    "contradicting_evidence": [],
                    "experiment": {"change": "No change", "predicted_outcome": "No change"},
                    "status": "SUSPECTED",
                }
            ]
        elif isinstance(request, DefenseRequest):
            common["edits"] = [
                {
                    "path": request.editable_files[0].path,
                    "search": "placeholder",
                    "replace": "placeholder",
                }
            ]
            common["rationale_evidence"] = [request.hypotheses[0].evidence[0]]
        else:
            common["cases"] = [
                {
                    "case_id": f"P{i}",
                    "intent": "Placeholder case",
                    "steps": [{"request": {"method": "POST", "path": "/"}}],
                    "expect": {"allowed_status": [400], "no_panic": True},
                }
                for i in range(1, 4)
            ]
        return common
