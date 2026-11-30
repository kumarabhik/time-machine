# Recorded demo response keys

Four live-recorded responses supplied for investigation `inv_3aedb100ce35ab2d` are copied verbatim into their exact role/key paths. Their `recording.origin` is `live-recorded`, model is `openai/gpt-oss-120b`, and capture metadata is preserved. The detective key replaces the prior hand-authored response at that same exact key.

| Role | Recording file | Origin |
|---|---|---|
| defense | `defense/sha256-16d7f68cd5ee63ce11d1aabc3843c77bd85c05af3ce38dadee4116a322945c96.json` | `live-recorded` |
| defense | `defense/sha256-8b2f28bdd4bed17649d53c5a21109cba582aa6ab53133501e1cce7b206a4b1f1.json` | `live-recorded` |
| detective | `detective/sha256-f1ef0f6915bd10f5f2de826e2fae55a7c5f54034668e2ad4c599c4bfa421297e.json` | `live-recorded` |
| prosecutor | `prosecutor/sha256-34ffe884020aec5d1be988d690e1420d9a66d3995d534a23203b272e05a2ac7e.json` | `live-recorded` |
| defense | `defense/DEFENSE_REPLAY_KEY_FROM_WORKER.json` (placeholder) | `hand-authored` |
| prosecutor | `prosecutor/PROSECUTOR_REPLAY_KEY_FROM_WORKER.json` (placeholder) | `hand-authored` |

The two `*_REPLAY_KEY_FROM_WORKER.json` files remain scripted examples and are not registered in `required-keys.txt`. Required keys are copied from the supplied filenames; Codex must never calculate or guess replay keys.

## Live-recorded responses from investigation inv_dcef610c5d87b04f

Copied byte-for-byte from the supplied capture directory. All four carry origin `live-recorded` and model `openai/gpt-oss-120b`.

| Role | Recording file | Origin |
|---|---|---|
| detective | `detective/sha256-56826692e6a9768e963031ae51357e1e46632c6c858e7a9499d9fe86dbe897f9.json` | `live-recorded` |
| defense | `defense/sha256-7a954446a03ca0766ec34042df8172f697abf051e4eb7e3f2564f9b73c4a49eb.json` | `live-recorded` |
| defense | `defense/sha256-ce60444fec86e1bbc592741f2a7b37c2fa31adf498c3df1df6d0a1247dfc3f11.json` | `live-recorded` |
| prosecutor | `prosecutor/sha256-8884fd2ad7fd75b0b40b0eaa26e0a60f8f684758f1bfe2c97517e3e997ba1947.json` | `live-recorded` |

## Live-recorded responses from investigation `inv_4f76db91a9ecf97c` (RES-095)

Copied unchanged from the run 7 live capture. All three carry `recording.origin = live-recorded`; Defense answers used `defense/v2`, and the Prosecutor answer used `prosecutor/v3`.

| Role | Recording file | Origin | Prompt |
|---|---|---|---|
| defense | `defense/sha256-2c119f4a4ad146f0ff5905cf565e0ab204e4f9485d6eabf640e9cd66eff88997.json` (attempt 1, fake fix) | `live-recorded` | `defense/v2` |
| defense | `defense/sha256-5c24cc8248c87e9b373072caf47a4f97934738864b0bca347bd63182df0d1b96.json` (attempt 2, real fix) | `live-recorded` | `defense/v2` |
| prosecutor | `prosecutor/sha256-1a5bb4537bc79eef0ec3643b18aa02a709fb8dff1af24528dddaa8abb810bbe0.json` (7 cases) | `live-recorded` | `prosecutor/v3` |
