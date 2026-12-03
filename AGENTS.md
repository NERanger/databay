# databay repository instructions

`databay` is a single-binary Go format-agnostic data vault and Streamable HTTP MCP catalog (`github.com/NERanger/databay`).

Non-goals for this repository include these boundaries.

- No format-specific built-in file inspectors in `internal/inspect`.
- No large binary payloads inlined inside MCP JSON-RPC tool arguments.
- No multi-node or distributed storage layer without an approved design decision.

## Engineering Principles

- Backward compatibility is not a default goal. Delete superseded code paths and
  contracts once removal is approved instead of keeping compatibility layers,
  fallbacks, or dual paths. Keep active documented contracts until an approved
  design change replaces them.
- Use the simplest implementation that satisfies current requirements. Do not
  add speculative abstractions, configuration, or indirection. Justify any complex
  mechanism with a concrete requirement, reproduced failure, or measured
  bottleneck, and explain why a simpler design fails. Optimize performance only
  with relevant measurements.
- Deliver the smallest end-to-end working version first, then layer capabilities
  onto stable behavior.
- Keep components modular with explicit responsibilities and separation of
  concerns. Preserve documented ownership and dependency rules.
- Before implementing new functionality or adding a dependency, check existing
  dependencies' documentation, APIs, and type definitions for the capability.
- Prefer a mature, maintained library when it lowers complexity or improves
  reliability. Do not reimplement common functionality without a concrete
  reason.
- Make architecture decisions for long-term evolution. Do not adopt a temporary
  design you already expect to replace.
- Before designing an unfamiliar solution, study how mature products, standards,
  or established implementations solve the problem. Prefer proven patterns and
  conventions.
- Before modifying, relaxing, bypassing, or replacing an existing mechanism,
  trace how it formed from git history, design docs, and tests to avoid
  A-to-B-to-A oscillation loops. Preserve or explicitly retire its historical
  invariants; if constraints conflict or the mechanism has already flipped
  repeatedly, stop and redesign from first principles instead of patching.

## Read first and document authority

Explicit user and runtime instructions apply first. Inside this single-module repository, this root `AGENTS.md` governs all packages. Document authority follows this order.

1. This root [AGENTS.md](AGENTS.md).
2. Authoritative reference docs in [docs/index.md](docs/index.md), [docs/architecture.md](docs/architecture.md), and [docs/contracts.md](docs/contracts.md).
3. Operational guides in [docs/testing.md](docs/testing.md) and registered workflows.
4. Overview and deployment examples in [README.md](README.md) and `git log`.

## Design decision gate

Before changing package decomposition, mutable state owners, persistence boundaries, process or protocol boundaries, or HTTP, tus, MCP, CLI, SQLite, or config contracts, complete four steps.

1. Document current repository evidence with exact file paths, tests, and symbols.
2. Present viable options and one recommendation with concrete tradeoffs.
3. Obtain an explicit user decision.
4. Update the affected files in `docs/` before or alongside implementation.

## Key architecture and state invariants

See [docs/architecture.md](docs/architecture.md) for the full module map and state table, and [docs/contracts.md](docs/contracts.md) for schemas and endpoints.

- Keep package dependencies acyclic. `cmd/databay` imports `internal/server`, `internal/client`, and `internal/model`. `internal/server` imports `internal/store`, `internal/blob`, `internal/inspect`, and `internal/model`. `internal/client` imports `internal/blob` and `internal/model`. `internal/store` imports `internal/inspect` and `internal/model`. `internal/model`, `internal/blob`, and `internal/inspect` have zero internal dependencies.
- Keep one runtime owner per mutable state domain. `blob.LocalStore` owns `<data-dir>/blobs/`. Embedded `tusd/v2` owns `<data-dir>/staging/tus/`. `store.Store` owns `<data-dir>/databay.db` (`MaxOpenConns(1)` and WAL). `client.Client` owns the local read-through cache. Never bypass these owners with direct writes.
- Treat `recordings_fts` as a derived SQLite projection rebuilt inside each mutating transaction by `Store.rebuildFTS`.
- Keep `internal/inspect` format-agnostic with zero built-in format inspectors unless an approved design change adds one.
- Enforce `server.ValidateBindSecurity` on non-loopback binds so the server refuses to start without `--token` or `--read-token` unless `--allow-insecure-no-auth` is set. Never emit raw bearer tokens in MCP tool outputs or logs.

## Verification commands

Run these default checks before finishing any code change.

```sh
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o ./bin/databay ./cmd/databay
```

Build to a temporary directory instead of `./bin/databay` when you do not want a local binary left in the working tree. See [docs/testing.md](docs/testing.md) for test package coverage and isolation rules.

## Safeguards and documentation sync

- Run live server and CLI checks against isolated temporary `--data-dir` and `--cache-dir` directories on loopback ports. Never write to a user's `./data`, `/var/lib/databay`, or `$HOME/.cache/databay`, and never stop processes by global name.
- Update [docs/architecture.md](docs/architecture.md), [docs/contracts.md](docs/contracts.md), [docs/testing.md](docs/testing.md), [README.md](README.md), or `.agents/skills/verify-databay/SKILL.md` in the same change whenever you alter modules, state ownership, contracts, or runtime verification behavior.

## Repository Workflows

Before starting a matching task, read and follow the referenced workflow.

| Workflow | Use When | Do Not Use When | Path |
| --- | --- | --- | --- |
| `verify-databay` | Verifying live runtime behavior of the `databay` server, CLI, tus uploads, local cache, or `/mcp` endpoint against a built binary | Running unit-only edits, pure documentation updates, or static refactors where `go test -race ./...` is sufficient | `.agents/skills/verify-databay/SKILL.md` |

## Definition of done

- `go test -race ./...` and `go vet ./...` pass with zero failures.
- Live runtime verification via `verify-databay` passed when HTTP, tus, MCP, CLI, or storage behavior changed.
- Affected files in `docs/` match the code and contracts.
- `git status` and `git diff` contain no temporary test binaries or unrelated edits.
