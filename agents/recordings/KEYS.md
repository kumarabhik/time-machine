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