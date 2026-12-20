# Security Policy

## Security Model

`browserctl` runs strictly locally and talks only to the current user's Chrome instance:

- **Private Local Transport**: Native Messaging sockets and SQLite state live inside `0700` user-owned directories (`~/.local/share/browserctl/run`). Oversized output spills are written with `0600` permissions.
- **No Incognito Control**: The Chrome MV3 extension explicitly ignores incognito windows and tabs.
- **Deterministic Extension ID**: The `"key"` field in `extension/manifest.json` is an RSA **public** key (no private key is stored in this repository) used by Chrome to derive a stable unpacked extension ID (`nneigilhemhdalaeedgggkgmhceepdgj`) matching the local Native Messaging manifest's `allowed_origins`.
- **Privacy Scrubbing**: Network summaries and exports redact cookies, authorization headers, JWTs, API tokens, emails, and passwords by default while preserving long numeric business IDs as exact strings.
- **Non-Destructive Defaults**: File exports refuse to overwrite existing paths (`FILE_EXISTS`), borrowed user tabs refuse `close` without `--allow-borrowed` (`BORROWED_TAB`), and write commands support `--dry-run` preflight and `--operation-id` replay protection.
- **Pause Switch**: Clicking the Chrome toolbar icon toggles `OFF` mode and immediately disconnects the native host and detaches debuggers.

## Reporting a Vulnerability

Please report security issues privately via GitHub Security Advisories for this repository instead of opening a public issue.
