# databay documentation index

This index lists every repository document, its Diataxis mode, its authority tier, and its purpose.

| Document | Mode | Tier | Purpose |
| --- | --- | --- | --- |
| [AGENTS.md](../AGENTS.md) | Contract | 1 | Root repository instructions, engineering principles, invariants, and workflow routing |
| [architecture.md](architecture.md) | Reference | 2 | Package boundaries, allowed dependencies, runtime state owners, and failure semantics |
| [contracts.md](contracts.md) | Reference | 2 | CLI, REST, tus 1.0.0, MCP, configuration, deployment, and SQLite persistence contracts |
| [testing.md](testing.md) | How-to | 3 | Verification commands, test coverage map, runtime isolation rules, and live test scope |
| [verify-databay](../.agents/skills/verify-databay/SKILL.md) | How-to | 3 | Repeatable end-to-end verification workflow for the built binary |
| [README.md](../README.md) | Overview | 4 | User quickstart, CLI summary, and container or service deployment overview |

No architecture decision records, proposals, or historical planning documents live in `docs/`. Commit history in `git log` holds the rationale for past changes, such as commit `43cd773` removing the built-in MCAP inspector.
