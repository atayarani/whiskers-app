# Security and privacy

Whiskers is a local macOS bookmark browser for a single-user, trusted computer. Read these boundaries before pointing it at a personal vault.

## Network and local access

In read-only mode, the Finder app reads the selected vault through a bundled helper that returns one snapshot and exits. It does not open a network listener. For editing, the app starts its bundled companion on loopback and stops it when the app quits. It can also use a companion that you started.

- **Loopback only.** The companion listens only on `127.0.0.1` and rejects requests whose `Host` header does not match its listening address. This blocks DNS rebinding.
- **Unauthenticated local reads.** `GET /bookmarks.json` and `GET /v1/vault-health` do not require tokens. Any local program that reaches `127.0.0.1:<port>` without an `Origin` header can read the active vault snapshot, including titles, URLs, tags, collections, and managed descriptions. The health report includes registered tag names and candidate records, but no private notes. Do not run Whiskers on a shared or untrusted host.
- **Browser origin isolation.** Only `POST /v1/captures`, `GET /v1/captures/options`, and `POST /v1/captures/check` accept the configured `WHISKERS_CAPTURE_ORIGIN` (`chrome-extension://<32-char-id>`). These routes require the capture token. Suggestions contain collection and tag names only. The check accepts one URL in the request body and returns only whether that URL is already in the vault.
- **Strict desktop client.** The desktop disables environment HTTP proxies, rejects companion redirects, caps snapshot responses at 8 MiB, and verifies the expected vault path. The web view uses a strict Content Security Policy (`default-src 'self'`) and loads no remote assets.
- **Explicit outbound requests.** Only **Check links** and **Enrich inbox** preview send requests to saved sites. Requests include the saved path and query, but no cookies, authorization headers, or referrer. Both disable proxies, verify public addresses before connecting (including after redirects), cap redirects, concurrency, timeouts, and response sizes, and reject private destinations, embedded credentials, and nonstandard ports. Enrichment never sends third-party search queries.

## Write capabilities and tokens

- **Read-only by default.** Write endpoints stay disabled until their tokens are explicitly configured.
- **Separate 256-bit tokens.** Capture (`-capture-token-file` or `WHISKERS_CAPTURE_TOKEN`) and desktop management (`WHISKERS_DESKTOP_TOKEN`) each require 64 hexadecimal characters and must use different values. A browser capture token cannot authorize desktop management. Desktop management actions require `WHISKERS_DESKTOP_TOKEN` on either `-test-vault` or `-live-vault`.
- **Private token files.** `-capture-token-file` and `-desktop-token-file` require an absolute path to a non-symlink regular file with no group or other permissions (`mode & 0077 == 0`). Prefer these options over environment variables for long-running services so tokens stay out of plists and process environments. Any program that runs as your user can read these files, so a program with your access can also use the desktop token to change the vault.
- **Finder app.** The DMG app saves the vault path, port, and desktop token file path in `~/.config/whiskers` (directory `0700`, files `0600`). It never saves the token there. It creates a 256-bit desktop token unless the companion setup already has one. It ignores `WHISKERS_DESKTOP_TOKEN`. `-read-only` and the in-app read-only choice make the Go backend refuse every change.
- **Companion verification.** Before the app sends a token to an existing service, the service must serve the expected vault and a process must hold the writer lock of that vault. The token travels only over loopback. These checks do not authenticate the process that listens on the port. A program that runs as your user can read the token file in any case.
- **Vault-bound apps (deprecated).** An app from `scripts/package-desktop.sh` is read-only unless you package it with `--desktop-token-file`. That bundle contains the path of the token file, not the token. `scripts/desktop-editing.sh` adds or removes that path.
- **Undo.** Only the desktop token can read or reverse changes. The companion keeps the prior text of changed files in memory, never on disk, and drops it when it stops.
- **Opening pages and Git status.** **Open** passes only `http` and `https` addresses without credentials to the browser. The Git summary runs `git status` with optional locks and `core.fsmonitor` turned off. `git status` can still run content filters that the repository names, so only an app or command that you set up for one vault runs it. The DMG app does not.
- **Desktop bookmark links.** The launch URL contains a SHA-256 digest of the exact page URL, not the URL itself or either token. A digest is not a secret and does not grant access. The desktop can only select a matching bookmark in its current vault. It does not follow the page URL or write files.
- **Browser token storage.** The Chrome extension saves its capture token in `chrome.storage.local` (not `chrome.storage.sync`), scoped to that local browser profile. Avoid pasting tokens through synced or shared clipboards.
- **Unpacked extension public key.** The PEM block in `scripts/build-live-extension.cjs` is an RSA public key, not a secret. It fixes the unpacked extension ID (`gbojakjodplhoeahhcjmgiedebppfegn`). Capture authorization relies on the per-user capture token, not the extension ID alone.

- **Review queue.** Review decisions require the desktop token. The companion checks the vault path and bookmark revision. It refuses destination collisions. The review queue does not create tags or collections.
- **Inbox enrichment.** Reading the enrichment queue and applying enrichment require the desktop token. The companion never fetches remote pages or creates tags or collections. It checks the vault path, capture revision, and tag registry revision, keeps saved URLs unchanged, refuses destination collisions, routes fetch failures to `_failed/fetch/`, and preserves unknown metadata and private notes.
- **Broken bookmark corrections and bulk apply.** Broken-link moves, collection merges, and bulk tag rename, merge, or removal require the desktop token and a one-time confirmation from the latest preview. The companion revalidates every affected file and registry revision before applying, refuses stale previews, avoids overwrites, preserves child collections and private notes, and reports partial failures.

## Vault boundaries and privacy

- **Explicit vault guard.** Opening a vault requires an absolute path, an existing `_inbox/` directory, and the exact first-line marker in `AGENTS.md` (`# Bookmarks Vault — Test Fixture` for `-test-vault` or `# Bookmarks Vault — Agent Contract` for `-live-vault`).
- **Path confinement.** Companion reads and writes run inside Go's `os.Root`. Symlinks inside the vault are skipped or rejected.
- **Collection moves.** The companion checks the source revision and the existing destination collection. It preserves the filename and refuses to overwrite a destination file.
- **Reversible moves.** Trash and restore require an exact SHA-256 file revision, refuse to overwrite an existing destination, preserve notes below `<!-- /llm-managed -->` on restore, and never permanently delete files.
- **Backups.** A backup contains private notes. It goes into a new folder with mode `0700` outside the vault. The process that holds the writer lock makes it, and it fails if a file changes during the copy.
- **Single-companion lock.** A write-enabled companion takes an exclusive advisory lock on the vault directory before listening. A second companion with writes enabled cannot take the same lock. Read-only processes do not take the lock. Older companions and external editors do not honor it.
- **Private notes and local artifacts.** Only the authorized desktop edit preview returns private notes. Keep your vault and its Git history outside this repository. Put private notes below `<!-- /llm-managed -->`; without that marker, the reader can display the full Markdown body. Do not distribute local `.app` bundles because `Contents/Resources/*-target.json` embeds your local vault path.

## Reporting a vulnerability

Report security issues privately through GitHub Security Advisories (Private Vulnerability Reporting) on this repository instead of opening a public issue.

Use synthetic examples only. Never attach personal bookmark files, private URLs, companion logs, or pairing tokens.
