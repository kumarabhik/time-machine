"""Build the demo payment-service Git repository with a known, faulty history (roadmap D03/D04).

The result is a standalone repo, like a customer's, that Time Machine checks out by commit:

    c0  correct version (demo/payment-service-go, tests excluded, deps vendored)
    c1  zero installments  -> divide by zero        (demo/history/c1-*.json)
    c2  missing customer   -> nil pointer           (demo/history/c2-*.json)
    c3  refund progress    -> divide by zero on duplicate refund (demo/history/c3-*.json)

Author/committer names and dates are fixed, so the same inputs always give the same SHAs.

Usage (from the repo root):
    uv run --no-project python -I scripts/build_demo_history.py [--out var/repos/payment-service]

Writes <out>/../payment-service.commits.json mapping commit ids to full SHAs.
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SERVICE = ROOT / "demo" / "payment-service-go"
HISTORY = ROOT / "demo" / "history"

C0_DATE = "2026-11-20T10:00:00+00:00"
C0_MESSAGE = "feat: payment-service with installment plans and refunds\n"
AUTHOR = ("Demo Developer", "dev@example.test")


def run(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> str:
    result = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    if result.returncode != 0:
        sys.exit(f"command failed: {' '.join(cmd)}\n{result.stdout}\n{result.stderr}")
    return result.stdout.strip()


def git_env(date: str) -> dict[str, str]:
    env = dict(os.environ)
    env.update(
        GIT_AUTHOR_NAME=AUTHOR[0], GIT_AUTHOR_EMAIL=AUTHOR[1], GIT_AUTHOR_DATE=date,
        GIT_COMMITTER_NAME=AUTHOR[0], GIT_COMMITTER_EMAIL=AUTHOR[1], GIT_COMMITTER_DATE=date,
    )
    return env


def commit(repo: Path, message: str, date: str) -> str:
    run(["git", "add", "-A"], repo)
    run(["git", "commit", "--quiet", "--no-gpg-sign", "-m", message], repo, git_env(date))
    return run(["git", "rev-parse", "HEAD"], repo)


def apply_edits(repo: Path, edits: list[dict[str, str]], step: str) -> None:
    """Apply search/replace edits. Each search must match exactly once (same rule as the patch applier)."""
    for i, edit in enumerate(edits):
        path = repo / edit["path"]
        text = path.read_text(encoding="utf-8")
        count = text.count(edit["search"])
        if count != 1:
            sys.exit(f"{step} edit {i} ({edit['path']}): search matched {count} times, expected exactly 1")
        path.write_text(text.replace(edit["search"], edit["replace"]), encoding="utf-8", newline="\n")


def empty_dir(path: Path) -> None:
    """Delete everything inside path but keep path itself (it may be a shell's or editor's
    working directory on Windows). Handles Git's read-only object files."""

    def make_writable_and_retry(func, target, _exc):  # type: ignore[no-untyped-def]
        os.chmod(target, stat.S_IWRITE)
        func(target)

    for child in path.iterdir():
        if child.is_dir() and not child.is_symlink():
            shutil.rmtree(child, onexc=make_writable_and_retry)
        else:
            os.chmod(child, stat.S_IWRITE)
            child.unlink()


def copy_service(dst: Path) -> None:
    def ignore(_dir: str, names: list[str]) -> set[str]:
        return {n for n in names if n.endswith("_test.go") or n == "vendor"}

    shutil.copytree(SERVICE, dst, ignore=ignore, dirs_exist_ok=True)
    shutil.copy(ROOT / ".gitattributes", dst / ".gitattributes")
    # The vendored build must not depend on anything outside the repo (§32.4).
    run(["go", "mod", "vendor", "-o", str(dst / "vendor")], SERVICE)


def verify(repo: Path, commits: dict[str, dict[str, str]]) -> None:
    """Check out each commit offline and run demo/history/verify/history_check_test.go against it."""
    check = HISTORY / "verify" / "history_check_test.go"
    for cid, info in commits.items():
        with tempfile.TemporaryDirectory() as tmp:
            tree = Path(tmp)
            archive = subprocess.run(["git", "archive", "--format=tar", info["sha"]], cwd=repo, capture_output=True, check=True)
            subprocess.run(["tar", "-xf", "-"], cwd=tree, input=archive.stdout, check=True)
            shutil.copy(check, tree / "api" / "history_check_test.go")
            env = dict(os.environ, TM_HISTORY_COMMIT=cid, GOFLAGS="-mod=vendor", GOPROXY="off")
            result = subprocess.run(["go", "test", "-count=1", "-run", "TestHistory", "-v", "./api/"],
                                    cwd=tree, env=env, capture_output=True, text=True)
            for line in result.stdout.splitlines():
                if "signature:" in line or line.startswith(("--- ", "    history")):
                    print(f"  {line.strip()}")
            if result.returncode != 0:
                sys.exit(f"verify {cid} FAILED\n{result.stdout}\n{result.stderr}")
            print(f"verify {cid} ok ({info['sha'][:7]})")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", default=str(ROOT / "var" / "repos" / "payment-service"))
    parser.add_argument("--verify", action="store_true", help="run the behavior check at every commit")
    args = parser.parse_args()
    out = Path(args.out).resolve()

    if out.exists():
        empty_dir(out)
    out.mkdir(parents=True, exist_ok=True)
    copy_service(out)

    run(["git", "init", "--quiet", "-b", "main"], out)
    run(["git", "config", "core.autocrlf", "false"], out)
    run(["git", "config", "commit.gpgsign", "false"], out)

    commits: dict[str, dict[str, str]] = {}
    sha = commit(out, C0_MESSAGE, C0_DATE)
    commits["c0"] = {"sha": sha, "date": C0_DATE, "bug": "none (correct version)"}

    for spec_path in sorted(HISTORY.glob("c*.json")):
        spec = json.loads(spec_path.read_text(encoding="utf-8"))
        apply_edits(out, spec["edits"], spec["id"])
        sha = commit(out, spec["message"], spec["date"])
        commits[spec["id"]] = {"sha": sha, "date": spec["date"], "bug": spec["bug"]}

    manifest_path = out.parent / "payment-service.commits.json"
    manifest_path.write_text(json.dumps(commits, indent=2) + "\n", encoding="utf-8")
    for cid, info in commits.items():
        print(f"{cid} {info['sha']}")
    print(f"wrote {manifest_path}")
    if args.verify:
        verify(out, commits)


if __name__ == "__main__":
    main()
