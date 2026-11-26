"""Defense output policy checks; the actual patch applier is owned by Kiro."""

from __future__ import annotations

from agents.contracts_gen.agent_io import DefenseRequest, DefenseResponse
from agents.prosecutor import SemanticOutputError

BLOCKED_PARTS = {
    "test",
    "tests",
    "protected-tests",
    "testdata",
    "golden",
    "contracts",
    "holdout",
    "holdouts",
    "mock",
    "mocks",
    "vendor",
    "migration",
    "migrations",
}


def is_editable_path(path: str) -> bool:
    if not path or "\\" in path or path.startswith("/") or ":" in path:
        return False
    parts = path.split("/")
    if any(part in {"", ".", ".."} for part in parts):
        return False
    lowered = [part.lower() for part in parts]
    filename = lowered[-1]
    if any(part in BLOCKED_PARTS for part in lowered):
        return False
    if (
        filename in {"go.mod", "go.sum", "dockerfile"}
        or filename.startswith("dockerfile")
        or filename.endswith(".dockerfile")
    ):
        return False
    if filename.endswith("_test.go") or filename.startswith("test_"):
        return False
    return not (".test." in filename or ".spec." in filename)


def validate_defense_output(request: DefenseRequest, response: DefenseResponse) -> None:
    if request.meta.attempt_number is None or not 1 <= request.meta.attempt_number <= 3:
        raise SemanticOutputError("Defense attempt number must be between one and three.")
    allowed_paths = {item.path for item in request.editable_files if is_editable_path(item.path)}
    cited_evidence = {
        str(evidence_id)
        for hypothesis in request.hypotheses
        for evidence_id in [
            *(item.root for item in hypothesis.evidence),
            *hypothesis.contradicting_evidence,
        ]
    }
    for edit in response.edits:
        if not is_editable_path(edit.path) or edit.path not in allowed_paths:
            raise SemanticOutputError(
                "Defense edit path is not in the safe editable-file allowlist."
            )
    if any(str(item.root) not in cited_evidence for item in response.rationale_evidence):
        raise UnknownEvidenceCitation("Defense rationale cites an unknown evidence ID.")


class UnknownEvidenceCitation(SemanticOutputError):
    """Defense cited an evidence ID not included in its hypotheses."""
