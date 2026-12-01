"""System evaluation from the stored investigations in tm-db (design §32.11, §35.4). Read only.

No LLM call is made. It reads what the seven user-approved live runs and the G3 replay runs
left in the database and prints:

1. one row per live patch attempt (case reports, not a rate: their setups differ);
2. reproduction: baselines reproduced / attempted, for G3's counted pass and for every stored
   investigation;
3. timing: seconds per verified attempt, and per reproduce-only investigation.

    python -I scripts/eval/system_eval.py

The database is reached with `docker exec <container> psql`; set TM_DB_CONTAINER to override
the default `time-machine-tm-db-1`.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from stats import rate, timing

CONTAINER = os.environ.get("TM_DB_CONTAINER", "time-machine-tm-db-1")

# The seven user-approved live runs, in order, with the setup recorded in SYSTEMS.md. These are
# selectors and context, not results: every outcome below is read from the database.
LIVE_RUNS: tuple[tuple[str, str, str], ...] = (
    (
        "inv_3aedb100ce35ab2d",
        "RES-074",
        "zero-installments case; detective/defense/prosecutor v1; every role live; 8-min cap",
    ),
    (
        "inv_dcef610c5d87b04f",
        "RES-085",
        "refund case; detective v2, defense v1, prosecutor v2; every role live; 8-min cap",
    ),
    (
        "inv_70b2dc20ecc5db24",
        "RES-088",
        "refund case; detective v2, defense v1, prosecutor v3; every role live; route_setup added",
    ),
    (
        "inv_6a50669c6a20d219",
        "RES-089",
        "refund case; detective v2, defense v2, prosecutor v3; every role live; 8-min cap",
    ),
    (
        "inv_5bcd16fe22e9e170",
        "RES-090",
        "refund case; Detective replayed, Defense v2 + Prosecutor v3 live; 12-min cap; 60 s agent deadline",
    ),
    ("inv_f3bdba4d130f9c13", "RES-093", "same as RES-090"),
    (
        "inv_4f76db91a9ecf97c",
        "RES-095",
        "same as RES-090 plus Codex C34 and a 120 s agent deadline",
    ),
)

# G3's counted pass (SYSTEMS.md RES-096): 01:32 to 01:51 IST on 2026-12-01.
G3_WINDOW = ("2026-11-30 20:01:00+00", "2026-11-30 20:22:00+00")
# The replay trials on the G3 stack after Codex C35 and the agents rebuild (RES-096), including
# the single run and the uncounted first pass, which ran the same code and recordings.
G3_DAY_TRIALS = ("2026-11-30 19:33:00+00", "2026-11-30 20:22:00+00")


class QueryError(Exception):
    pass


def query(sql: str) -> list[dict]:
    wrapped = f"select coalesce(json_agg(t), '[]'::json) from ({sql}) t"
    cmd = [
        "docker",
        "exec",
        CONTAINER,
        "psql",
        "-U",
        "tm",
        "-d",
        "timemachine",
        "-At",
        "-v",
        "ON_ERROR_STOP=1",
        "-c",
        wrapped,
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        raise QueryError(proc.stderr.strip() or f"psql exit {proc.returncode}")
    return json.loads(proc.stdout)


def _ids(ids: list[str]) -> str:
    for i in ids:
        if not i.replace("_", "").isalnum():
            raise ValueError(f"bad investigation id {i!r}")
    return ",".join(f"'{i}'" for i in ids)


def live_section() -> str:
    ids = [r[0] for r in LIVE_RUNS]
    inv = {
        r["id"]: r
        for r in query(f"""
        select id, status, reproduction_status, candidate_verdict, causal_confidence, failure_reason,
               round(extract(epoch from completed_at - started_at))::int as secs
        from investigations where id in ({_ids(ids)})""")
    }
    attempts = query(f"""
        select p.investigation_id, p.attempt_number, p.status, p.provenance, v.verdict,
               jsonb_array_length(p.literal_warnings) as literal_warnings
        from patches p
        left join verdicts v on v.investigation_id = p.investigation_id and v.attempt_number = p.attempt_number
        where p.investigation_id in ({_ids(ids)}) order by p.investigation_id, p.attempt_number""")
    missing = [i for i in ids if i not in inv]
    if missing:
        raise QueryError(f"live investigations not in the database: {missing}")
    lines = [
        "| Run | Investigation | Setup | Attempt | Patch | Provenance | Verdict | End state | Time |",
        "|---|---|---|---|---|---|---|---|---|",
    ]
    for inv_id, res, setup in LIVE_RUNS:
        i = inv[inv_id]
        end = i["status"] + (f" ({i['failure_reason']})" if i["failure_reason"] else "")
        rows = [a for a in attempts if a["investigation_id"] == inv_id]
        for a in rows:
            warn = (
                f", {a['literal_warnings']} literal warning"
                if a["literal_warnings"]
                else ""
            )
            lines.append(
                f"| {res} | `{inv_id}` | {setup} | {a['attempt_number']} | {a['status']}{warn} | "
                f"{a['provenance']} | {a['verdict'] or 'none (not verified)'} | {end} | {i['secs']} s |"
            )
    judged = [a for a in attempts if a["verdict"]]
    by_verdict = ", ".join(
        f"{v} {sum(a['verdict'] == v for a in judged)}"
        for v in ("GUILTY", "UNPROVEN", "PROVEN")
    )
    lines += [
        "",
        (
            f"Live patch attempts: {len(attempts)}; judged: {len(judged)} ({by_verdict}); "
            f"not judged: {len(attempts) - len(judged)}."
        ),
    ]
    return "\n".join(lines)


def reproduction_section() -> str:
    g3 = query(f"""
        select mode, reproduction_status from investigations
        where created_at between '{G3_WINDOW[0]}' and '{G3_WINDOW[1]}'""")
    every = query("select reproduction_status from investigations")
    if not g3:
        raise QueryError("no investigations in the G3 window")

    def counts(rows: list[dict]) -> tuple[int, int, int]:
        attempted = [r for r in rows if r["reproduction_status"] != "NOT_ATTEMPTED"]
        matched = sum(r["reproduction_status"] == "MATCHED" for r in attempted)
        return matched, len(attempted), len(rows) - len(attempted)

    gm, ga, gn = counts(g3)
    em, ea, en = counts(every)
    return "\n".join(
        [
            "| Population | Baselines reproduced (MATCHED) / attempted | Not attempted |",
            "|---|---|---|",
            f"| G3 counted pass (3 runs x 4 cases, plus the 3 trials' own baselines) | {rate(gm, ga)} | {gn} (missing-context case, FORENSIC by design) |",
            f"| Every stored investigation, 2026-11-26 to 2026-11-30 | {rate(em, ea)} | {en} |",
        ]
    )


def timing_section() -> str:
    attempts = query(f"""
        select extract(epoch from v.issued_at - p.created_at)::float as secs
        from patches p join verdicts v on v.investigation_id = p.investigation_id and v.attempt_number = p.attempt_number
        join investigations i on i.id = p.investigation_id
        where p.status = 'VERIFIED' and p.provenance = 'REPLAY'
          and i.created_at between '{G3_DAY_TRIALS[0]}' and '{G3_DAY_TRIALS[1]}'""")
    trials = query(f"""
        select extract(epoch from completed_at - started_at)::float as secs from investigations
        where mode = 'reproduce_and_repair' and status = 'COMPLETED'
          and created_at between '{G3_DAY_TRIALS[0]}' and '{G3_DAY_TRIALS[1]}'""")
    repro = query(f"""
        select extract(epoch from completed_at - started_at)::float as secs from investigations
        where mode = 'reproduce_only' and status = 'COMPLETED'
          and created_at between '{G3_WINDOW[0]}' and '{G3_WINDOW[1]}'""")
    live = query(f"""
        select extract(epoch from v.issued_at - p.created_at)::float as secs
        from patches p join verdicts v on v.investigation_id = p.investigation_id and v.attempt_number = p.attempt_number
        where p.status = 'VERIFIED' and p.investigation_id in ({_ids([r[0] for r in LIVE_RUNS])})""")
    for name, rows in (
        ("attempts", attempts),
        ("trials", trials),
        ("reproductions", repro),
        ("live", live),
    ):
        if not rows:
            raise QueryError(f"no rows for {name}")
    return "\n".join(
        [
            "| What | Measure | Result |",
            "|---|---|---|",
            f"| One verified trial attempt, REPLAY | Defense patch stored to verdict issued (the Prosecutor call when the attempt has one, candidate build, every case x 3 repeats) | {timing([r['secs'] for r in attempts])} |",
            f"| One verified trial attempt, LIVE Defense and Prosecutor | same | {timing([r['secs'] for r in live])} |",
            f"| Whole trial, REPLAY, GUILTY then PROVEN | investigation started to completed | {timing([r['secs'] for r in trials])} |",
            f"| Reproduce only (G3 counted pass) | investigation started to completed | {timing([r['secs'] for r in repro])} |",
        ]
    )


def main() -> int:
    try:
        sections = [
            ("Live patch attempts (case reports)", live_section()),
            ("Reproduction", reproduction_section()),
            ("Timing", timing_section()),
        ]
    except (QueryError, ValueError) as e:
        print(f"system_eval: {e}", file=sys.stderr)
        return 2
    for title, body in sections:
        print(f"### {title}\n\n{body}\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
