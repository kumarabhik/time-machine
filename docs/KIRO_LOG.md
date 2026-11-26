# KIRO_LOG — How Kiro was actually used

Dated, factual entries only (design doc §32.14). Record what Kiro **did**: specs it generated, hooks that fired, steering that changed its output, MCP tools it called. Don't record plans. The hackathon write-up is built from this file.

Entry format:

```markdown
### YYYY-MM-DD — <feature: Spec | Hook | Steering | MCP | Agent>
- **What:** e.g. `/spec new replay-manifest` generated requirements.md, design.md, tasks.md
- **Drove:** which module or roadmap IDs it shaped
- **Outcome:** what changed because of it (a bug caught, a test generated, code shaped by steering)
- **Evidence:** commit hash, file path, screenshot
```

---

### 2026-11-25 — Setup (authored outside Kiro, not yet used by Kiro)
- **What:** Claude Code wrote 6 steering files in `.kiro/steering/` (architecture, languages, security, agents, design, testing) and `.kiro/settings/mcp.json` with the Context7 MCP server. The root `AGENTS.md` is also loaded by Kiro CLI automatically.
- **Drove:** F02, F05
- **Outcome:** Pending. The first real Kiro entry comes when the 4 core specs are generated with `/spec new` in kiro-cli 3.5.0.
- **Evidence:** first commit

### 2026-11-25 — Hooks (authored outside Kiro, not yet observed firing)
- **What:** Claude Code wrote `.kiro/hooks/protected-guard.json` (PreToolUse/write blocks edits to protected tests, holdouts, business contracts, golden expectations, service allowlists), `test-on-write.json` (PostToolUse/write runs the touched component's checks) and `rules-reload.json` (SessionStart + PostCompact re-read all `.md` files). Trigger strings limited to ones verified on kiro.dev (SYSTEMS.md DEC-013).
- **Drove:** F04
- **Outcome:** Pending. Run `/hooks` in kiro-cli 3.5 to confirm all three load, then try writing to `demo/holdouts/` to see the block.
- **Evidence:** guard script tested on 8 payloads (SYSTEMS.md RES-015)

### 2026-11-26 — Spec: `patch-court-trial` (written by the Kiro agent in the IDE chat, `/spec new` not run)
- **What:** The Kiro agent read AGENTS.md, WORK_SPLIT.md and design §28, §32.5, §32.8, §32.10, §33.2 to §33.5, §33.15, §33.19, §34.3, then wrote `.kiro/specs/patch-court-trial/requirements.md`, `design.md` and `tasks.md` with its file-write tools in the chat. The `/spec new` command and Kiro's spec UI were **not** used: the agent cannot run slash commands. If the hackathon write-up says "generated with `/spec new`", this entry contradicts it, so decide before submission (AGENTS Rule 10.2, design §32.14). Regenerating the three files through `/spec new` from the same prompt would settle it.
- **Drove:** F03 (spec), J01 to J05, J09, X01. Requirement 1 holds the §33.2 rules as 14 EARS criteria (FC-01 to FC-14) and a traceability table of G1 to G10 and the v1 J-tests. That table is the golden-suite test list for task 1.
- **Outcome:** Reading the code against the design surfaced ten requests to Claude Code (`docs/KIRO_STATUS.md`, RQ-1 to RQ-10). Two matter most: the manifest has no mock fixtures yet, so no candidate can reach PROVEN (RQ-2), and the agent client does not key Defense and Prosecutor calls by their request content (RQ-10). It also surfaced five assumptions the design leaves open (A-1 to A-5 in requirements.md).
- **Evidence:** the three spec files and the commit that adds them (before any code, design §34.3). No tests have been run: no code exists.
