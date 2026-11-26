#!/usr/bin/env bash
# Validate contracts/ and regenerate every client from them (design doc §30.3: contracts first).
# Never hand-edit generated files; change contracts/ and re-run this script.
#
#   bash scripts/gen-contracts.sh
#
# Requires: go, uv/uvx, node/npx.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

OPENAPI_TS_VERSION="7.13.0"
DATAMODEL_CODEGEN_VERSION="0.101.0"

echo "==> 1/4 Validate contracts"
uv run --no-project --with jsonschema --with pyyaml --with openapi-spec-validator \
  python contracts/validate.py

echo "==> 2/4 Go: types + std net/http strict server (oapi-codegen pinned in backend/go.mod)"
( cd backend/internal/api && go tool oapi-codegen -config oapi-codegen.yaml ../../../contracts/openapi.yaml )
bash scripts/gen-unimplemented.sh
( cd backend && go build ./... )

echo "==> 3/4 TypeScript: API types"
npx --yes "openapi-typescript@${OPENAPI_TS_VERSION}" contracts/openapi.yaml -o frontend/src/api/schema.d.ts

echo "==> 4/4 Python: Pydantic v2 models for agent I/O"
uvx --from "datamodel-code-generator==${DATAMODEL_CODEGEN_VERSION}" datamodel-codegen \
  --input contracts/agent-io.schema.json \
  --input-file-type jsonschema \
  --output agents/src/agents/contracts_gen/agent_io.py \
  --output-model-type pydantic_v2.BaseModel \
  --use-standard-collections \
  --field-constraints \
  --use-union-operator \
  --target-python-version 3.11 \
  --use-title-as-name \
  --disable-timestamp \
  --formatters black isort 2>/dev/null

echo "==> Done. Generated: backend/internal/api/gen/, frontend/src/api/schema.d.ts, agents/src/agents/contracts_gen/agent_io.py"
