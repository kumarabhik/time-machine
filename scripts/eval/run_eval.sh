#!/usr/bin/env bash
# Reproduce every number in docs/EVALUATION.md with one command (design §32.11, §35.4).
#   bash scripts/eval/run_eval.sh
# 1. The harness's own tests. 2. The Judge golden suite (go test; no LLM, no database).
# 3. The system results read from the stored investigations in tm-db (read only; needs
#    `docker compose up -d tm-db`). No LLM call is made by any step.
set -euo pipefail
cd "$(dirname "$0")/../.."

PY="${PYTHON:-python}"

echo "== harness tests"
"$PY" -I -m unittest discover -s tests/eval

echo
echo "== Judge golden suite (backend/internal/judge, G1-G10 and the [v1] J-tests)"
"$PY" -I scripts/eval/golden_eval.py

echo
echo "== System results (tm-db, stored investigations)"
"$PY" -I scripts/eval/system_eval.py
