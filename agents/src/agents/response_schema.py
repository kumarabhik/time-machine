"""Role response schemas derived from the shared AgentIO contract."""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any

SCHEMA_METADATA = {"$comment", "default", "description", "examples", "title"}


def load_response_schema(role: str, schema_path: Path | None = None) -> dict[str, Any]:
    """Return the role response schema without role/meta, normalized for strict mode."""
    if schema_path is None:
        configured_path = os.environ.get("AGENT_IO_SCHEMA_PATH")
        schema_path = Path(configured_path) if configured_path else _find_contract_path()
    try:
        contract = json.loads(schema_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        raise RuntimeError("Unable to load contracts/agent-io.schema.json") from exc
    definitions = contract.get("$defs")
    if not isinstance(definitions, dict):
        raise RuntimeError("AgentIO contract has no definitions.")
    definition_name = f"{role.title()}Response"
    response_schema = definitions.get(definition_name)
    if not isinstance(response_schema, dict):
        raise RuntimeError(f"AgentIO contract has no {definition_name} definition.")

    expanded = _expand_references(response_schema, definitions)
    properties = expanded.get("properties")
    if not isinstance(properties, dict):
        raise RuntimeError(f"AgentIO {definition_name} has no properties.")
    model_properties = {
        name: value for name, value in properties.items() if name not in {"role", "meta"}
    }
    schema = {
        name: value
        for name, value in expanded.items()
        if name not in SCHEMA_METADATA | {"properties", "required"}
    }
    schema["type"] = "object"
    schema["properties"] = {
        name: _strict_schema(value, required=True) for name, value in model_properties.items()
    }
    schema["required"] = list(model_properties)
    schema["additionalProperties"] = False
    return schema


def _find_contract_path() -> Path:
    module_path = Path(__file__).resolve()
    candidates = (
        module_path.parents[3] / "contracts" / "agent-io.schema.json",
        module_path.parents[2] / "contracts" / "agent-io.schema.json",
    )
    for candidate in candidates:
        if candidate.is_file():
            return candidate
    return candidates[0]


def _expand_references(schema: Any, definitions: dict[str, Any]) -> Any:
    if isinstance(schema, list):
        return [_expand_references(item, definitions) for item in schema]
    if not isinstance(schema, dict):
        return schema
    reference = schema.get("$ref")
    if isinstance(reference, str) and reference.startswith("#/$defs/"):
        definition = definitions.get(reference.removeprefix("#/$defs/"))
        if not isinstance(definition, dict):
            raise RuntimeError(f"Unknown AgentIO schema reference {reference}.")
        return _expand_references(definition, definitions)
    return {
        key: _expand_references(value, definitions)
        for key, value in schema.items()
        if key not in SCHEMA_METADATA
    }


def _strict_schema(schema: Any, *, required: bool) -> Any:
    if isinstance(schema, list):
        return [_strict_schema(item, required=True) for item in schema]
    if not isinstance(schema, dict):
        return schema
    normalized = {
        key: _strict_schema(value, required=True)
        for key, value in schema.items()
        if key not in SCHEMA_METADATA | {"required", "properties", "additionalProperties"}
    }
    properties = schema.get("properties")
    if schema.get("type") == "object" and isinstance(properties, dict):
        original_required = set(schema.get("required", []))
        normalized_properties: dict[str, Any] = {}
        for name, property_schema in properties.items():
            nested = _strict_schema(property_schema, required=name in original_required)
            if name not in original_required:
                nested = _nullable(nested)
            normalized_properties[name] = nested
        normalized["properties"] = normalized_properties
        normalized["required"] = list(properties)
        normalized["additionalProperties"] = False
    elif schema.get("type") == "object" and "additionalProperties" in schema:
        normalized["additionalProperties"] = _strict_schema(
            schema["additionalProperties"], required=True
        )
    elif schema.get("type") == "object" and schema.get("additionalProperties") is False:
        normalized["additionalProperties"] = False
    return normalized


def _nullable(schema: Any) -> dict[str, Any]:
    if isinstance(schema, dict) and schema.get("type") == "null":
        return schema
    if (
        isinstance(schema, dict)
        and isinstance(schema.get("anyOf"), list)
        and any(isinstance(item, dict) and item.get("type") == "null" for item in schema["anyOf"])
    ):
        return schema
    return {"anyOf": [schema, {"type": "null"}]}
