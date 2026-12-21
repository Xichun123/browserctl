# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.1] - 2026-12-21

### Changed
- Disabled automatic `Browserctl` Chrome tab grouping on `open` (removed `--no-group`; explicit `--group <name>` remains opt-in) to avoid triggering Chrome's auto-saved/synced Tab Groups accumulation across sessions and devices.

## [0.2.0] - 2026-12-21

### Added
- Native browser dialog support (`dialog status|accept|dismiss [text]`) with automatic `dialog_opened` / `DIALOG_OPEN` pause-and-report handling instead of deadlocking CDP calls.
- Default collapsed `Browserctl` Chrome tab group for newly opened background tabs (`--group` / `--no-group` override) and safe bulk cleanup via `close --all-opened` (with `--dry-run`, protecting borrowed/paused/user-taken tabs).
- `--out` export (`.json`/`.csv`/`.xlsx`/`.txt`) for `eval` and `exec`, plus global `--json` compatibility flag.
- Multi-profile macOS/Linux Chrome profile detection (`Local State` + Browserctl extension lookup) with silent `--no-startup-window` cold-start and warm-wake recovery when Chrome is left open with zero active profile windows (e.g. Profile Picker).

### Improved
- `read --format markdown` / `article` now prefers semantic main/article containers (excluding nav/footer chrome), preserves paragraph breaks, and renders structured Markdown (headings, fenced code blocks, inline code, nested lists, quotes, tables, links).
- `extract table` and `extract list` now flatten into real tabular rows with preserved column order when exporting to `.csv`/`.xlsx`; `.xlsx` preserves native numeric (`t="n"`) and boolean (`t="b"`) cell types.
- Background-tab infinite scroll (`extract --scroll`) now wakes Chromium compositor frames silently without stealing focus and tolerates transient virtualized-feed pauses.
- `extract rows --fields` now accepts `.` / `:scope` self-selectors and reports exact failing field/selector diagnostics on `INVALID_SELECTOR`.
- `chrome-error://` tabs now recover cleanly via same-session `go`/`reload`/`back`/`forward`; `network start` is idempotent with `alreadyRecording` and `since`.
- Per-command `--limit` unit/range docs in `help`/`schema` (e.g., `snapshot` `1–1000` controls vs `read` `1–100000` chars), complete `bulk`/`batch`/`operations` schema examples, and 10 categories of actionable error hints (`LOAD_FAILED`, `TAB_BUSY`, `TIMEOUT`, `NOT_RECORDING`, `NO_DIALOG`, `FIELD_NOT_FOUND`, `TOO_LARGE`, etc.).
- Updated bundled Agent Skill (`skills/browserctl/`) with tab reuse, dialog, network, and `sandbox` fallback guidance.

### Fixed
- Guard flags (`--if-visible`, `--if-hidden`, `--if-text`, `--if-url`) now resolve existing `--session`/`--tab` targets in split `batch` calls and evaluate properly on standalone commands (`status: "unchanged"` when skipped).
- Parser now rejects missing option values followed by another `--flag` instead of silently consuming the flag name as a value.

## [0.1.0] - 2026-12-20

### Added
- Pure-Go (`CGO_ENABLED=0`) single binary serving CLI, Chrome Native Messaging host (`__host`), and reusable CDP debug host (`__debug-host`) with zero runtime dependencies.
- Bundled Chrome MV3 extension (`extension/`) with Native Messaging bridge, multiplexed Unix domain sockets, parallel batched `DOM.getBoxModel` viewport filtering (`boxModels`), internal `chrome://` page routing, and toolbar pause toggle (`OFF`).
- Agent-first CLI contract (`browserctl/1`): single-source-of-truth command registry (`help <cmd> === schema <cmd>`), deduplicated option groups, on-demand Draft 2020-12 `--response-schema`, silent `stderr`, control-fields-first JSON envelopes, global options in any position, and zero raw-input echo on usage errors.
- Default `28 KiB` response byte budget with `0600` `spill_file` and `spill_shape` structural fingerprints (`--max-bytes` / `--raw` opt-in).
- `snapshot` enriched with visible `<select>` option values and hoisted `data_structures` table/pagination selector hints; verified value/excerpt echoes on `fill`, `select`, and `--after`; `fill --value` / `--stdin`; case-insensitive text wait defaults (`--exact` opt-in).
- SQLite WAL exclusive tab sessions (`--session`), borrowed-tab safety (`use` / `forget` / `BORROWED_TAB`), cross-process `--operation-id` idempotency receipts (`operations status/list`), real read-only `--dry-run` preflight checks, and concurrent `bulk` checkpoints with stdout NDJSON streaming.
- Network capture (`network start/list/detail/body/analyze/diff/messages/export`) with automatic credential/PII redaction, exact big-integer ID preservation, and JSON/CSV/XLSX/HAR export without external archive binaries.
- Isolated headless sandbox browser mode (`sandbox start/stop`, `--sandbox`) plus non-focus-stealing daily Chrome auto-start.
- Cross-platform release packaging (`scripts/package.sh`), SHA-256 verified installer (`scripts/install.sh`), bundled Agent Skill (`skills/browserctl/`), and GitHub Actions CI & attested Release workflows.
