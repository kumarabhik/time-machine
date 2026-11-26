#!/usr/bin/env sh
set -eu

agents_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$agents_dir"

uv run ruff format --check src tests
uv run ruff check src tests
uv run mypy --strict src
uv run pytest -q
