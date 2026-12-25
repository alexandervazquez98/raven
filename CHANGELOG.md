# Changelog

All notable changes to Raven are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

> **Note**: Raven is in an early testing phase (`0.x`). Minor versions may include
> breaking changes; the project will stabilize at `1.0.0` when the public surface
> is frozen.

## [Unreleased]

### Added

- **Networks for IP aliases (issue #35, second slice)** — `raven alias add` and `raven alias resolve` accept `--network`, and `ci_ref` and `resolve_ci_ref` accept `network`, so the same IP can belong to different CIs in separate networks. Without a network, an IP that matches several CIs in one source returns `ambiguous_ci_ref` and saves nothing. `raven alias conflicts` lists IPs already registered to several CIs. A `network` that is not a string is rejected.

### Changed

- **An IP can no longer be registered to two CIs by accident (issue #35, second slice)** — **behavior change:** `raven alias add` rejects an IP that belongs to another CI in any source, unless both aliases have different networks. Existing duplicates still load and resolve.
- **Alias file format** — `aliases.json` entries may include `network`. Update every Raven that shares the file before using networks: 0.5.0 and earlier drop `network` when they add an alias, and cannot load the file when one source has the same IP more than once.

## [0.5.0] - 2026-12-25

### Added

- **Observed identity check on `record_event` (issue #35, first slice / PR #38)** — `record_event` and `raven event ingest` accept an optional `observed_ci` object (`category`, `serial_number`, `mac`, `hostname`). A mismatch with the registered CI, or a MAC or hostname registered to another CI, saves nothing; MCP returns an `identity_conflict` error with structured details. Successful `record_event` responses add `identity.status` (`verified`, `partial`, or `unverified`) and `identity.compared_fields`. The observed data is not persisted. Limits are listed in `docs/ai-usage.md`.

### Changed

- **Metadata writes require a registered CI (issue #36 / PR #37)** — **behavior change:** `set_ci_metadata` and `raven metadata add` now return `component not found` and save nothing when the CI ID is not in the inventory; register it with `raven ci add` first. Relationship targets may still be unregistered, and metadata already stored for unregistered CIs remains readable.

### Security

- **Go 1.26.12 is now the minimum version (issue #41 / PR #42)** — picks up standard library fixes in `net/http` and `crypto/x509` that affect code Raven calls.
- **`buger/jsonparser` updated to 1.1.2 (PR #42)** — fixes a high-severity advisory in an indirect dependency; Raven does not call the affected code.
- **Repository hardening (PR #42)** — `SECURITY.md` explains how to report vulnerabilities privately, and CI actions are pinned to commit SHAs.

## [0.4.1] - 2026-09-20

### Added

- **Configurable data directory via `RAVEN_DATA_DIR` and `--data-dir` (issue #28 / PR #33)** — global CLI flag and environment variable override the default `~/.config/raven/` location. Useful for sandboxed evals, multi-tenant pipelines, and isolated container runs where operators need per-test storage without copying files. Precedence: `--data-dir` flag > `RAVEN_DATA_DIR` env var > `os.UserConfigDir()` default. Default behavior unchanged when neither is set. Both flag forms (`--data-dir X` and `--data-dir=X`) are supported, with whitespace trimming applied. 16 new subtests cover both flag forms, end-of-args edge cases, whitespace trim, and the full precedence matrix. Windows PowerShell resolution documented in `docs/integrations/open-webui.md` alongside the existing macOS/Linux bash block. `internal/app/paths.go` required no changes — path helpers already accept an arbitrary `configDir` parameter, so the override applies transparently through every existing CLI subcommand and the dashboard TUI.

### Changed

- **Drop redundant `raven_` prefix from MCP tool names (issue #27 / PR #32)** — the seven MCP tool constants are now exposed without the redundant prefix: `list_cis`, `record_event`, `get_timeline`, `get_ci`, `resolve_ci_ref`, `get_ci_metadata`, `set_ci_metadata`. Operators who connect an MCP client that auto-prefixes tool names by server name (e.g. Open WebUI) will now see clean names instead of `raven_raven_list_cis`-style double-prefixing. Slice 4 of v0.4.0 (PR #31) shipped with the old prefix; this release cleans it up retroactively. 8 files updated: 1 source file (`internal/mcp/server.go`), 1 test file (`internal/mcp/server_test.go`, including a new `TestToolNameConstants_NoPrefix` defensive test), 5 docs, 1 skill. Inline error strings in `readableRecordEventError` now use `ToolRecordEvent + ...` concatenation instead of hardcoded literals for consistency. **Breaking change for any MCP client with cached tool references** — operators must refresh the tool list in their MCP client config (e.g. re-add the server in Open WebUI's persistent tool registry) after upgrading to v0.4.1.

## [0.4.0] - 2026-09-20

### Added

- **Metadata sidecar at `~/.config/raven/metadata.json` (issue #23)** — optional, opt-in sidecar for typed attributes and topological relationships per CI. Keeps `domain.Component` immutable; CIs that don't need metadata never see or pay for it. Implements Option D as approved in the maintainer consensus comment. Verified end-to-end against the NetOps Orchestrator LLM (Qwen 3.5 9B + NORA RF telemetry on Cambium PMP 450i): 5/5 multi-turn reasoning gates PASS across all four slices.

  - **Slice 1 (PR #26)**: domain types in `internal/domain/metadata.go` — `MetadataSidecar`, `CIMetadataEntry`, `TypedValue` (sum type: `string | number | bool | enum`), `CIRelationship`; `Validate()` methods with sentinel errors (`ErrInvalidTypedValue`, `ErrMissingAttributeKey`, `ErrMissingRelationshipTargetCIID`, `ErrMissingRelationshipKind`, `ErrSelfReferentialRelationship`, `ErrUnsupportedSidecarVersion`); reuses shared `ErrDuplicateCIID`. Public constructors `StringValue`/`NumberValue`/`BoolValue`/`EnumValue` and `Raw() any` accessor on `TypedValue`. Per-entry validation; `ci_id` uniqueness across the sidecar; rejection of self-referential relationships.

  - **Slice 2 (PR #29)**: storage helpers `SaveMetadata` and `LoadMetadata` in `internal/storage/metadata.go`, mirroring `SaveComponents`/`LoadComponents`. Snake_case JSON with `0o600` perms, `0o755` parent dirs, `MetadataSidecarVersion = 1` schema version. Missing file returns an empty sidecar pinned to the current version. 10 unit tests covering roundtrip, parent-dir creation, tag discipline, missing file, invalid JSON, validation, unsupported version, duplicate ci_id, self-referential relationship.

  - **Slice 3 (PR #30)**: CLI commands — `raven metadata add --ci-id <id> [--attribute "k=v,k=v"] [--relationship "target=kind,target=kind"]` (upsert with MERGE semantics; attribute keys overwrite by key, relationships append), `raven metadata list [--limit N]` (tabular summary), `raven metadata show <ci-id>` (human-readable dump). Attribute values auto-type: `true`/`false` → BoolValue, parseable as float → NumberValue, else StringValue. New `app.MetadataPath` and a `loadMetadata` helper in `internal/cli/cli.go`. 14 tests + 6 sub-tests.

  - **Slice 4 (PR #31)**: MCP tools — `raven_get_ci_metadata(ci_id)` (read-only, idempotent; returns empty entry when no metadata exists) and `raven_set_ci_metadata(ci_id, attributes?, relationships?)` (destructive, idempotent; REPLACE semantics — omit preserves, empty clears, non-empty sets). Service layer gains `GetCIMetadata` and `SetCIMetadata` methods using `*map`/`*slice` pointer contracts to distinguish "not provided" from "provided as empty". 22 new tests + 1 extended.

## [0.3.0] - 2026-09-20

### Added

- **Optional filtering on `raven ci list` and `raven_list_cis` (issue #24 / PR #25)** —
  CLI command `raven ci list` gains four optional flags: `--category` (exact
  match), `--prefix` (case-sensitive prefix on `ci_id`), `--query`
  (case-insensitive substring across `ci_id`, `model`, and `notes`), and
  `--limit` (cap results after filtering). The MCP `raven_list_cis` tool
  schema gains the same four optional parameters. Backed by the new
  `service.ListFilter` struct and `Service.ListCIsWithFilter` method; the
  existing `Service.ListCIs` is preserved. Filters compose with AND. Empty
  filter values mean "no filter". Default no-arg behavior is byte-identical
  to v0.2.0.

## [0.2.0] - 2026-09-12

### Added

- **Setup AI integrations slice (issue #15)** — `raven setup` now includes the
  `raven-local-ai-guidance` slice that writes a managed block into `AGENTS.md`
  covering Gemini CLI, Ollama, and Codex project-local guidance. Hardened
  validation detects malformed, duplicate, and stale managed blocks via the
  new `validateManagedFilePresent` and `validateManagedBlockPresent` paths.
  `ActionManual` items surface as `ValidationManual` with operator-readable
  reasons instead of failing silently.
- **Main TUI dashboard (issue #19)** — The main TUI is now a navigable menu
  with five sections: Install, Inventory, Recent Memories, Search, Exit.
  Recent Memories shows the last 5 local Raven events sorted by `ObservedAt`
  (fallback to `IngestedAt`). Search filters events across 7 fields (CI ID,
  summary, details, source, type, severity, status) with a 20-match cap and
  total-count reporting. `cmd/raven/main.go` loads both components and events
  via the new `buildDashboardModel` wiring.
- **Agent contract template (issue #21)** — Shipped `.agents/assistant.yaml`
  declaring a `raven-incident-assistant` profile for MCP-aware clients. Uses
  the same managed-block markers as `raven setup` so future automation can
  adopt it without rewriting.

### Changed

- Documentation clarified that issue #15 first slice is project-local
  (`docs/agent-setup.md`, `docs/ai-usage.md`).
- Setup TUI plan review and apply summary now show per-item reasons for
  `ActionSkip` and `ActionManual` items, with separate `Validation failed`
  and `Manual` counts in the summary.

### Documentation (untagged since v0.1.0)

- **Open WebUI integration guide (PR #16 / PR #17)** — Added
  `docs/integrations/open-webui.md` covering how to wire Raven's local MCP
  server into Open WebUI as persistent memory for LLM-driven diagnostic
  workflows.
- **Memory model documentation (commit `2127491`)** — Added
  `How Raven memory works` section to `README.md` describing the
  CI-centered model: canonical `ci_id` → aliases → upstream references.

## [0.1.0] - 2026-06-07

Initial tagged release covering the setup TUI foundation and CI gates.

### Added

- Setup TUI tracker (PR #7)
- Setup TUI planner (PR #8)
- Approved apply and validation (PR #9)
- Setup TUI wizard model (PR #10)
- Setup templates and docs (PR #11)
- PR quality gates (PR #13) — required CI for `status:approved` linkage,
  `type:*` labels, and ShellCheck
