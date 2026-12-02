# GitHub integration (P2-15 webhooks, P2-04 human-approved pull requests)

Design §15, §18.1, §18.2, FR16; DEC-068. Built by Claude Code on `feat/claude-bonus` (CB1). Migration `0007_github.sql`.

## Verified webhooks: `POST /api/v1/webhooks/github`

GitHub signs each delivery with `X-Hub-Signature-256`: an HMAC-SHA256 of the raw body under the webhook secret. The API checks it, in constant time, **before the body is parsed**. For that reason this one route is served ahead of the OpenAPI router (`backend/cmd/api/github.go`, `mountWebhook`); the contract still documents it.

| Request | Answer | Stored? |
|---|---|---|
| No `TM_GITHUB_WEBHOOK_SECRET` on the API | 503 `WEBHOOK_NOT_CONFIGURED` | no |
| Body over 256 KB (with or without `Content-Length`) | 413 `PAYLOAD_TOO_LARGE` | no |
| Missing, malformed or wrong signature | 401 `INVALID_SIGNATURE` | no |
| Body not `application/json` (GitHub's form encoding) | 415 `UNSUPPORTED_MEDIA_TYPE` | no |
| Missing `X-GitHub-Event` or `X-GitHub-Delivery` (or over 64 / 128 characters) | 400 `MISSING_HEADER` | no |
| Signed but not valid JSON, a bad sha or timestamp | 400 `INVALID_PAYLOAD` | no |
| A delivery ID seen before (a replay, or GitHub's redelivery) | 200 `DUPLICATE`, nothing done again | already |
| `push` to a registered GitHub repository | 200 `PROCESSED`, commits recorded | yes |
| `deployment_status` with state `success` | 200 `PROCESSED`, deployment registered (I06) | yes |
| Any other event (`ping`, `issues`, ...), another state, an unregistered repository | 202 `IGNORED` / `UNKNOWN_REPOSITORY`, with the reason | yes |
| `deployment_status` that conflicts with an existing deployment of the same ID | 409 `DEPLOYMENT_CONFLICT` | no (a fixed redelivery is processed) |

- Only verified deliveries are stored, so an unsigned flood cannot fill `github_deliveries`.
- A push's commit messages are stored as untrusted text (they may carry prompt injection, §33.14). A push payload does not give each commit's parent, so `parent_sha` stays unknown rather than guessed.
- A deployment's service is `deployment.payload.service` if it is registered on that repository, or else the repository's only service. Otherwise the delivery is ignored and says why. An optional `deployment.payload.image_digest` must look like `sha256:<64 hex>`.

**Setting it up on GitHub:** repository Settings → Webhooks → payload URL `https://<host>/api/v1/webhooks/github`, content type `application/json`, the same secret as `TM_GITHUB_WEBHOOK_SECRET` (at least 16 characters), events `push` and `deployment_status`. The repository must be registered with `provider = 'github'` and `name = 'owner/repo'`. No API registers one yet (`POST /projects/{id}/repositories` is not built), so on the demo stack every push is `UNKNOWN_REPOSITORY`.

## Human-approved pull request: `POST /api/v1/patches/{patchId}/pull-request`

Body: `{"dry_run": true}`. `dry_run` defaults to true; no other field is accepted.

1. **Permission:** `auth.Can(principal, create_pr)`. §18.2 says "with explicit permission" for both developers and admins, so even an admin needs the grant (`Principal.CanCreatePR`). Viewers, guests and ingest tokens are always refused (403).
2. **Only a PROVEN patch:** the patch's own verdict must be PROVEN, the patch VERIFIED, and the verdict must carry a PROVEN certificate (409 `NOT_PROVEN` otherwise). The patch must belong to the caller's project (404 otherwise).
3. **The same bytes the Judge verified:** the stored edits are applied again to the base commit with the patch applier, using the manifest's editable paths. The resulting tree hash must equal the stored one (409 `PATCH_MISMATCH` otherwise).
4. **Recorded before anything is sent:** an audit event (`pull_request.dry_run` or `pull_request.send`, who and what), an evidence-ledger entry (`source = pull_request`, digest = sha256 of the PR body), and a `pull_requests` row, in one transaction.
5. **Dry run:** the response is the exact branch (`timemachine/<patch id>`), base, commit (message, tree hash, every changed file's full content and sha256), title and body. **Nothing is contacted.**
6. **Real send** (`dry_run: false`): needs `GITHUB_REPOSITORY` and `GITHUB_TOKEN` on the API (409 `GITHUB_NOT_CONFIGURED` otherwise). It creates one commit on top of the base, a branch and a pull request. Only one real pull request per patch (409 `PULL_REQUEST_ALREADY_SENT`); a GitHub failure is 502, recorded as FAILED, and never reported as sent. **Never run against a real repository in this project so far:** the tests use a fake GitHub server only.

The PR body is built from the certificate: verdict, scope sentence, baseline, fidelity, causal confidence, the repeat policy, every evidence hash, the changed files, and "Not deployed to production". It says that a human merges and Time Machine never does.

**UI:** the verdict screen shows a "Create PR (dry run)" button only for PROVEN, only with the live API, and only when the trial names the PROVEN patch. The UI never sends a real pull request.

## Configuration (API)

| Variable | Meaning |
|---|---|
| `TM_GITHUB_WEBHOOK_SECRET` | Webhook secret, at least 16 characters. Empty: webhooks answer 503. |
| `GITHUB_REPOSITORY`, `GITHUB_TOKEN` | Both or neither (the API refuses to start with one). Neither: dry runs only. |
| `GITHUB_BASE_BRANCH` | The pull request's base, default `main`. |

## Limits

- Until access control (P2-21, Kiro) sets `CanCreatePR` from a stored grant, no token has the grant, so every pull request request, dry runs included, is refused with 403 on the running stack. The service and handler are tested with a granted principal.
- A real send expects the base commit to exist in `GITHUB_REPOSITORY`. The demo's history is a local repository, so a real pull request for the demo would fail at "read base commit" (502).
- Webhook deliveries are matched to a project through the registered repository; there is one webhook secret per API.
