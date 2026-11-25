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
