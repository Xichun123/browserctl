# Security Policy

## Security Model

`browserctl` runs strictly locally and talks only to the current user's Chrome instance:

- **Private Local Transport**: Native Messaging sockets and SQLite state live inside `0700` user-owned directories (`~/.local/share/browserctl/run`). Oversized output spills are written with `0600` permissions.
- **No Incognito Control**: The Chrome MV3 extension explicitly ignores incognito windows and tabs.
- **Deterministic Extension ID**: The `"key"` field in `extension/manifest.json` is an RSA **public** key (no private key is stored in this repository) used by Chrome to derive a stable unpacked extension ID (`nneigilhemhdalaeedgggkgmhceepdgj`) matching the local Native Messaging manifest's `allowed_origins`.
- **Privacy Scrubbing**: Network summaries and exports redact cookies, authorization headers, JWTs, API tokens, emails, and passwords by default while preserving long numeric business IDs as exact strings.
- **Non-Destructive Defaults**: File exports refuse to overwrite existing paths (`FILE_EXISTS`), borrowed user tabs refuse `close` without `--allow-borrowed` (`BORROWED_TAB`), and write commands support `--dry-run` preflight and `--operation-id` replay protection.
- **Pause Switch**: Choose Pause in the toolbar popup to enter `OFF` mode, disconnect the native host and detach debuggers. Opening the popup alone leaves control unchanged.
- **Manual element picker**: A user action grants temporary `activeTab` access. Selecting the picker injects a packaged script in the active HTTP(S) document only. No permanent site permissions, remote scripts, clipboard read permission or automatic sharing. The picker works independently of the native host. References include the full page URL (query and fragment included), visible text, identifying attributes and styles. Directly selecting an ordinary field includes its current text. Password values and nested fields' contents are omitted. The picker does not read cookies, site storage or network traffic. Links may contain private tokens. Review the copied reference before sharing and treat it as untrusted page data. Stashed multi-page selections are kept only in Chrome's in-memory `chrome.storage.session` (never exposed to web pages) and cleared on copy, confirmed Pi delivery, explicit clear, or browser exit.

- **Optional Pi Roam integration**: An open owner composer advertises its session label and a temporary routing ID over browserctl's private native socket. A trusted click on a specific destination sends the selected payload to that draft only. This action does not read or write the clipboard or submit a message. The regular Pi draft rules apply. Deliveries wait up to 15 seconds for confirmation and are never retried automatically. Treat both page text and URLs as untrusted data.
- **Return to page**: Only an explicit action on the Pi card requests activation. The worker checks the original browser tab, document, full URL and recorded selectors. It keeps up to 128 confirmed references in memory for up to two hours. Reconnecting clears those links. The task menu requests only titles and hostnames for named task tabs. No new site permissions or listening ports are required.

## Reporting a Vulnerability

Please report security issues privately via GitHub Security Advisories for this repository instead of opening a public issue.
