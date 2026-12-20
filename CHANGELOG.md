# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
