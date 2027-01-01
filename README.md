# Zensu CLI

## Local AI-work recovery

`zensu ai-work recover --session <capture-key>` inspects this worktree's active
receipt and that session's archives without authentication or network requests.
Use the exact key supplied by the plugin. To free a blocked slot while preserving
every byte, run `zensu ai-work recover --session <capture-key> --archive <active-receipt-sha256> --confirm`.
The digest comes from inspection and prevents archiving a changed receipt.

`zensu ai-work recover --session <capture-key> --restore <archived-receipt-sha256> --confirm`
checks the archive digest and creates a paused working copy in an empty active
slot, retaining the original archive byte-for-byte. It only sets `capturePaused`
using the flag already honored by all five plugins; unknown JSON values remain
unchanged. An explicit validated `begin` is required before reporting resumes. An occupied slot, held lock, symlink or damaged archive is refused.
Archives use `<git-dir>/zensu-ai-work-v1/recovery/<capture-key>/<sha256>.json`.
The CLI preserves opaque bytes, including legacy fields and frozen pending events.
It never assigns a product/feature, submits a report, accepts a result or deletes
server history. A legacy receipt still requires a new explicitly scoped goal;
every restored valid receipt requires an explicit original-goal begin before retrying.
A pending request may already exist on the server after a lost response: check
the original work history before manual resubmission and retain its event ID.

A GitHub-CLI-style command-line tool for [Zensu](https://zensu.dev) — manage
products, features, and authentication from your terminal. Cross-platform
(Linux / macOS / Windows).

The CLI is a thin client over the Zensu REST API and the OAuth 2.0 + PKCE
subsystem. It works against the hosted service and any self-hosted deployment.

## Install

No Go toolchain required for any option except the last two.

### Homebrew (macOS / Linux)

```bash
brew install --cask mkitconsulting/tap/zensu
```

Taps `MKITConsulting/homebrew-tap` and installs the latest release. Upgrade with
`zensu update`, which runs Homebrew for you, or with `brew upgrade --cask zensu`.
The macOS binary is signed with an Apple Developer ID
and notarized by Apple, so it runs without a Gatekeeper prompt.

### Install script (Linux / macOS)

```bash
curl -fsSL https://zensu.dev/install.sh | sh
```

Installs the latest release binary to `/usr/local/bin`. Override with
`ZENSU_INSTALL_DIR=...`, pin a version with `ZENSU_VERSION=vX.Y.Z` (the `v` is optional).

The script checks the Ed25519 signature of the release checksums against the zensu
release keys it embeds, with OpenSSL 3 or later (on macOS the Homebrew `openssl@3`
when the system OpenSSL is LibreSSL; `ZENSU_OPENSSL=<path>` names another binary),
and then the SHA-256 of the archive. Once it has a verifier, a wrong signature always
stops the install. A missing signature stops it for the latest release and for every
release after v0.18.0, which are all signed. Without an OpenSSL 3 that verifies Ed25519
(checked against a known test vector first), or for an older release without a
signature, it says so and checks only the checksums;
`ZENSU_REQUIRE_SIGNATURE=1` (any value but `0`) makes both cases fail.
`ZENSU_RELEASE_URL=<url>` downloads from a mirror of the release assets
(`<url>/<tag>/<asset>`) and needs `ZENSU_VERSION`.

### Install script (Windows / PowerShell)

```powershell
irm https://zensu.dev/install.ps1 | iex
```

Installs the latest release to `%LOCALAPPDATA%\Programs\zensu` and adds it to your
user `PATH` (restart the terminal afterwards; `$env:ZENSU_NO_MODIFY_PATH=1` leaves the
`PATH` alone). Override with `$env:ZENSU_INSTALL_DIR`, pin a version with
`$env:ZENSU_VERSION`. Only `amd64` is published; on Windows arm64 it installs the amd64
build, which runs under emulation. Like the script for Linux and macOS, it checks the
Ed25519 signature of the release checksums before it downloads the archive, and then the
archive's SHA-256, with the same rules and variables: OpenSSL 3 or later verifies the
signature (`openssl` on the `PATH`, else the OpenSSL that Git for Windows bundles, found
next to the `git` on the `PATH` or under Program Files; `$env:ZENSU_OPENSSL=<path>` names
another binary). Once it has a verifier, a wrong signature always stops the install. A
missing signature stops it for the latest release and for every release after v0.18.0.
Without a verifier, or for an older release without a signature, it says so and checks
only the checksums; `$env:ZENSU_REQUIRE_SIGNATURE=1` makes both cases fail.
`$env:ZENSU_RELEASE_URL` installs from a mirror and needs `$env:ZENSU_VERSION`.

### Prebuilt binaries

Download the archive for your OS/arch from the
[releases](https://github.com/MKITConsulting/zensu-cli/releases), extract, and put
`zensu` on your `PATH`. Each release ships `tar.gz` (Linux/macOS), `zip`
(Windows), and a `..._checksums.txt`.

### Docker

```bash
docker run --rm ghcr.io/mkitconsulting/zensu-cli:latest --help
```

### Go toolchain

```bash
go install github.com/MKITConsulting/zensu-cli/cmd/zensu@latest
```

### From source

```bash
make build        # -> bin/zensu
make install      # -> $GOBIN/zensu
make commands     # -> docs/commands.json, see docs/commands.md
```

## Updates

```bash
zensu update           # update to the latest release, the way zensu was installed
zensu update --check   # only report: current and latest version, install method, update command
```

`zensu update` finds out how it was installed and updates accordingly:

| Installed with | What `zensu update` does |
| --- | --- |
| Homebrew cask | runs `brew update --quiet`, then `brew upgrade --cask mkitconsulting/tap/zensu` with the `brew` of the Homebrew installation that owns zensu, and checks that the new version is installed |
| Install script or prebuilt archive (also inside a container) | downloads the latest release, verifies it and replaces the binary in place |
| The `ghcr.io/mkitconsulting/zensu-cli` image | prints `docker pull ghcr.io/mkitconsulting/zensu-cli:latest` |
| The retired Homebrew formula (`Cellar/zensu`) | prints the switch to the cask: `brew uninstall --formula zensu && brew install --cask mkitconsulting/tap/zensu` |
| A system package manager (`/usr/bin`, Nix, Snap) | asks you to update with that package manager |
| Go toolchain (`go install`) or a source build | prints `go install github.com/MKITConsulting/zensu-cli/cmd/zensu@latest` |

When a newer release exists, `zensu update` changes nothing for the image, the
formula and system packages and exits `1`; a development build always exits `1`.

An in-place update only installs a release whose checksum file carries a valid
Ed25519 signature from a zensu release key built into the CLI, and only an archive
whose SHA-256 matches that file. It runs the new binary once (`--version`) before
swapping it in, never calls `sudo` itself (re-run `sudo zensu update` when the
install directory is not writable) and leaves the installed binary untouched when
any check fails. Releases up to v0.18.0 are unsigned: update from those once by
re-running the installer you used, then `zensu update` takes over. `--json` prints
`currentVersion`, `latestVersion`, `updateAvailable`, `installMethod`,
`updateCommand` and `updated`.

`zensu` checks GitHub for a newer release at most once every 24 hours and, when
one exists, prints a one-line hint (`run: zensu update`) to stderr after your
command finishes. The check is cached, never blocks the command, and is
automatically skipped in non-interactive contexts (pipes, redirects, CI) and when
running as root. Opt out entirely by setting `ZENSU_NO_UPDATE_CHECK` (or the
conventional `NO_UPDATE_NOTIFIER`).

### Release signing (maintainers)

Every release signs `zensu_<version>_checksums.txt` into
`zensu_<version>_checksums.txt.sig` with the Ed25519 key in the
`ZENSU_RELEASE_SIGNING_KEY` secret of the `release` environment; the release fails
without it. `internal/update/keys.go` lists the public keys `zensu update` trusts,
and `releasesign sign` refuses a key that file does not list. `make snapshot` skips
signing.

Generate the key outside the repository; `keygen` prints the public key for
`keys.go`. Store the private key in the `release` environment and allow only `v*`
tags to deploy to it (Settings → Environments), so no other branch or workflow can
read it:

```bash
go run ./internal/tools/releasesign keygen --private-key ~/zensu-release-signing.key
gh secret set ZENSU_RELEASE_SIGNING_KEY --env release --repo MKITConsulting/zensu-cli < ~/zensu-release-signing.key
go run ./internal/tools/releasesign verify --in zensu_<version>_checksums.txt --sig zensu_<version>_checksums.txt.sig
```

Keep an offline copy of the private key, then delete `~/zensu-release-signing.key`.

To rotate the key, add the new public key to `keys.go`, to `release_keys` in
`install.sh` and to `Get-ReleaseKeys` in `install.ps1` (tests keep the three lists equal)
and ship a release; then put both private
keys into the secret, one per line, so releases carry both signatures until no
supported CLI depends on the old key alone.

### Releasing (maintainers)

The coverage action installs the CLI release named by the default of its `version`
input, so every release bumps that default first:

1. In a pull request, set `default:` of the `version` input in
   `actions/coverage/action.yml` to the new tag, such as `v0.23.0`, and merge it.
2. Tag the merge commit and push the tag.

Before goreleaser runs, the release workflow fails when the action's default differs
from the tag and names the fix, so the CLI the action was tested with is the CLI it
installs.

## Review Zensu hooks in Codex

After updating the `zensu@zensu` plugin in Codex, run this command in a terminal.

```sh
zensu codex trust
```

The CLI verifies the [official release](https://github.com/MKITConsulting/zensu-codex/releases),
its ZIP checksum, the installed files and the registered commands. It compares
the installed version with the previous immutable release and lists changed
files and the status of each Zensu hook. Use `--from` if you skipped versions.
With no earlier release it shows the whole plugin. Use `--diff` to see the
patch. For binary and very large files it shows sizes and SHA-256 digests.

### Approve in Codex Desktop

With pending hooks, the CLI checks the active profile's local
`marketplace.json` and the hook keys on the installed `zensu@zensu` page.
It prints the link and opens that page in Desktop.

1. Review the changes in the terminal. Check the plugin, version, profile and
   pending count in Desktop. If they differ, close the page and review again.
2. Click **Trust all** under **Hooks** on the **Zensu plugin page**. This
   button applies to Zensu only. The general chat prompt can include hooks
   from other plugins. To decline, leave the button untouched.

Hooks can run outside the sandbox. Approval applies across projects in this
Codex profile. Desktop saves the approvals and reloads its configuration for
loaded chats. Previously registered chats can pick up the new Zensu context
on the next message. Merely opening the page does not refresh chats.

The CLI never writes approvals in Desktop mode. It watches for a local
configuration change for up to two minutes, then checks the saved hashes
and installed release in a fresh Codex process. Ctrl+C stops the check.
If you close Desktop or the check times out, use `--preview` to see the
current status. If no enabled hooks need approval, the CLI skips the page.

```sh
zensu codex trust --json                  # read-only JSON summary
zensu codex trust --preview --diff        # full review without opening Desktop
zensu codex trust --from 0.13.3           # compare with the last version you reviewed
zensu codex trust --no-open               # print the checked link without launching or waiting
zensu codex trust --terminal              # review and confirm in the terminal
```

### Approve in the terminal

Use `--terminal` if Desktop is unavailable. SSH and headless Linux sessions
default to this mode. If Desktop could also trust a disabled or managed hook,
the CLI stops before opening the page and offers this narrower mode.
Enter a file number for one patch or `diff` for all changes. Press Enter to
cancel. Type `trust` once to approve only pending, enabled, unmanaged Zensu
hooks. The CLI rechecks the selection and release, makes a version-checked
write and verifies the saved approvals. It asks the shared server to reload
only if it has loaded chats. Desktop may use a separate server.

All modes require Codex on `PATH` and public GitHub access. The CLI uses
`CODEX_HOME` or the default `~/.codex`. No Zensu login, Git checkout or
background service is needed. JSON, previews and redirected input or output
never grant trust, open Desktop or contact the shared server.

## Authentication

```bash
# Browser login (OAuth2 + PKCE, opens your browser)
zensu auth login

# Non-interactive / CI: log in with an API key
zensu auth login --with-token zsk_xxx
echo "$ZENSU_API_KEY" | zensu auth login --with-token -

zensu auth status      # who am I, token expiry
zensu auth token       # print the token for scripting
zensu auth logout
```

A key without the `read` scope, such as a key of the **CI pipeline** profile (scope
`ci`), logs in as well; the CLI then says that only the commands its scopes allow
work, such as `zensu ci`.

Credentials are stored in `hosts.json` under the config dir (resolved as
`$ZENSU_CONFIG_DIR`, else `$XDG_CONFIG_HOME/zensu`, else `~/.config/zensu`) with
`0600` permissions.

Every write to `hosts.json` — a token refresh, `auth login`, `auth logout` and the identity
backfill of `auth status` — holds the lock file `hosts.json.lock` beside it. Parallel zensu
processes, such as several agents or sessions, therefore rotate the refresh token once and adopt
the stored result. Presenting an already rotated refresh token again makes the server revoke the
whole token family, which would sign out every process. A process whose stored login was signed
out or moved to another host in the meantime stops with an error instead of writing it back.

### Self-hosted

Point the CLI at any Zensu deployment:

```bash
zensu --api-url https://zensu.internal.example.com products list
# or
export ZENSU_API_URL=https://zensu.internal.example.com
```

OAuth endpoints are discovered via `/.well-known/oauth-authorization-server`
(falling back to `/oauth/authorize` + `/oauth/token`), only when a login or a token refresh
needs them.

## Commands

Commands are grouped by resource. Run `zensu <group> --help` for the subcommands
and flags of each group.

| Group | Manages |
| --- | --- |
| `auth` | Authenticate `zensu` with a Zensu host (see [Authentication](#authentication)) |
| `products` | Products |
| `features` | Features |
| `subfeatures` | Sub-features of a feature |
| `dependencies` | Dependencies between features (see [Dependencies between features](#dependencies-between-features)) |
| `tiers` | Pricing tiers and per-feature tier availability |
| `roadmap` | Product roadmaps |
| `journeys` | User journeys |
| `security` | Feature security classification, tests, reviews, and posture |
| `ghost` | Ghost scans, feature candidates and detected dependencies (see [Dependencies from a ghost scan](#dependencies-from-a-ghost-scan)) |
| `pulse` | Development sessions |
| `ai-work` | Authenticated work declarations, progress facts, status reads and result submissions; human acceptance stays in the web UI |
| `work` | Work orders for autonomous delivery: dispatch, claim, session reporting, questions, decisions |
| `plan` | Work plans: push plan files, follow their status, approve, finalize, abandon |
| `link` | Link tests, docs, and source files to a feature |
| `ci` | Upload commits, pull requests and coverage from a CI pipeline (see [Use in CI](#use-in-ci)) |
| `knowledge` | Load feature context packages, record agent/source retrievals, search passages and inspect knowledge items |
| `design` | Inspect a product's design system |
| `mocks` | Upload and inspect a feature's design mocks |
| `wiki` | Wiki pages |
| `org` | Inspect the organization |
| `doc` | Generate documentation context and CLAUDE.md templates |
| `meta` | Agent integration and workflow guidance helpers |
| `codex` | [Review and approve Zensu plugin hooks](#review-zensu-hooks-in-codex) |
| `update` | Update `zensu` itself (see [Updates](#updates)) |
| `completion` | Shell completion scripts (see [Shell completion](#shell-completion)) |

Context retrieval receipts are explicit: `zensu knowledge context-pack ZEN-42 --json --agent codex`
returns a `load_id`. Pass it to `zensu knowledge get <item-id> --json --context-load <load-id>`
for relevant source reads. Use the actual host label (`codex`, `claude-code`, `copilot`,
`kiro`, `antigravity`, `gemini-cli` or `cli`). The feature context board groups these
server-processed retrievals by package, authenticated account and server time. The
agent label is client-declared. A receipt does not prove model comprehension, and
local file reads are not recorded. Reads without these flags preserve the original
GET behavior. The backend must support context-load receipts; errors are never
silently replaced by untracked reads. Plugins and CLI are released separately.

Context JSON preserves the backend's relevance split: read `layers` first, then
consult `related_layers` as a separate metadata index when a specific task question
needs more evidence. Both groups retain `relevance`, `reason` and the full directed
`path`; sharing a document or container does not establish a dependency. The CLI
does not eagerly fetch either group's sources. Choose individual items and use
`knowledge get --context-load` with the same receipt. If `truncated` is true, use
targeted `knowledge search --query "<terms>" --json` and correlated item reads;
increasing depth does not prove completeness. Older backends without `related_layers`
return unseparated context and require an explicit relevance assessment by the agent.

Pulse treats the server-side privacy setting as authoritative. When tracking is
disabled, `zensu pulse start` and `zensu pulse end` succeed as no-ops and explain
that nothing was recorded. With `--json`, they preserve the machine-readable
`{"status":"tracking_disabled"}` response so integrations can skip follow-up
commands when no session id was created. Agent integrations should use
`--minimal-json`, which returns only `id` or `status` and omits user, organization,
project-path, changed-file, and feature metadata. Failures in minimal mode use
stable local messages and never reflect remote response data. Pulse session
arguments and enabled responses must contain canonical UUIDs; `pulse end` also
requires the response id to match the requested session. Pass changed paths with
one `--changed-file <path>` per file so commas and surrounding whitespace remain
part of the filename; the legacy comma-separated `--changed-files` flag remains
available for compatibility.

`zensu plan push <file>` drafts a work plan from a Markdown plan file. Before its first write it
refuses a revision that is an open item of another live plan, naming the item, the revision and
that plan (`zensu plan abandon <plan id>` frees it), and new features beyond the organization's
feature allowance; `--dry-run` reports the same refusals. `task` links the work order of a
one-item plan, and `scope_summary` belongs to new features and to `new_revision: true` items.
`zensu plan status <plan id> --watch` retries timeouts, refused or reset connections, responses
cut off mid-body, 429 and 5xx with backoff, prints one stderr line per retry and stops after five
failed polls in a row; TLS failures, refused redirects and an invalid API URL end it at once. An
agent key claims only in products whose automation policy allows it:
`zensu work policy set --product <product id> --add-allowed-key <key id>` adds one,
`--remove-allowed-key` takes one off and `--allowed-key` replaces the list. The command writes
the policy back with the version it read; when someone changed it in between, it reads the
policy again and repeats the change. It makes at most three attempts and notes each repeat on
stderr. A Zensu server from before this check refuses the version; the command then writes once
without it and says on stderr that a simultaneous change is not detected. Only an admin or owner
may change the allowed keys: when a member's key flags change the list, the server answers
`403 agent_keys_admin_only` and the error says that an admin or owner must change the keys.

`zensu work list` takes `--status` more than once or as a comma-separated list
(`--status blocked,queued`) and `--sort created|queue|blocked`; `queue` is the claim order and
`blocked` orders by the time an order blocked. `zensu work events <order id>` lists the events
oldest first, in the order the server stored them. With `--newest-first` it lists the newest
events first, `--per-page` at a time, and its last line names the `--before <seq>` value that
shows the next older slice. A server that does not support this order yet makes the command
fail instead of showing the events oldest first.

Both merge confirmations name the merged head. `zensu work confirm-merge <order id> --head-sha
<sha>` must match the head the order recorded, or the server answers `409 head_mismatch`; the
error points to `--acknowledge-head-mismatch`, which confirms the merge at the other head and
records that decision on the order. `zensu plan confirm-merge <plan id> --head-sha <sha>` must
match the final PR head the plan recorded. When the final PR moved on, record it again with
`zensu plan finalize <plan id> --pr-url <url> --pr-number <n> --head-sha <sha>` and then
confirm the merge. A Zensu server from before the plan head check refuses the head; the command
then confirms once without it and says so on stderr.

### Secure Wiki images

```sh
zensu wiki images policy --product "$PRODUCT_ID"
zensu wiki images upload --product "$PRODUCT_ID" --file ./dashboard.png --json
```

The upload accepts a regular local PNG/JPEG/WebP file, reads the server limits,
and sends its bytes for sanitization. It never fetches an image URL. The result
contains `reference=wiki-asset:<uuid>`, dimensions, byte size and MIME type.
Embed that reference in a page in the same product:
`![Weekly totals](wiki-asset:<uuid> "Dashboard"){width=50%}`.
Omit the suffix for automatic sizing; use integer 1–100% or 1–4096px otherwise.
Height stays proportional and width fits the current content column. This is a
Zensu Markdown extension; other renderers may show the suffix literally.

Uploads are private and do not publish pages. Use the same author for upload and
first save, keep references in the same product, and explicitly save the page.
Unreferenced uploads expire after 30 days; saved pages/revisions retain them.
Use meaningful alt text, empty alt only for decorative images, and escape
Markdown metacharacters. Never invent UUIDs or embed remote/HTML/data/blob images.
`zensu doc gen-context` carries `markdownGuidance` with these authoring rules.

This command requires the backend release adding `/api/wiki/images/{productID}`;
release that backend before this CLI. It uses the existing configurable API URL,
normal read/write scopes and BlobStore, including self-hosted storage. A 413
requires a smaller file; 429 is retryable. Uploads are bounded to 10 MiB and the
lower server policy. Pixel/format validation remains authoritative on the server.

`zensu wiki create` creates new pages only and never changes an existing one. The server derives
the new page's path from the title, or for a feature-linked page from the feature and the doc
type, for example `/custom/<slug of the title>` or `/features/<feature slug>/<doc type>`. When a
page already exists at that path, the server answers `409` with the code `PAGE_EXISTS` and leaves
the page unchanged, and the command fails with
`error: a wiki page already exists at <path> (<page id>) and was left unchanged; use "zensu wiki update <page id>" to change it (status 409)`.
With `--json` the error line carries `status` 409 and no `code`, because `PAGE_EXISTS` does not
match the code pattern described under [Errors](#errors). `zensu wiki update <page id>` changes an
existing page. The check needs Zensu backend v0.89.2 and wiki v0.15.1 or later; an older server
ignores it, updates the existing page and the command still reports a created page.

A typical `products` / `features` flow:

```bash
zensu products list
zensu products get <product-id>
zensu products create --name "My Product" --type public   # public | internal | hybrid

zensu features list --product <product-id> [--status testing]
zensu features get <feature-id>
zensu features create --product <product-id> --component <component-id> --title "Login" [--slug login]
zensu features update <feature-id> --title "New title" [--description ... --priority ...]
zensu features status <feature-id> testing
```

`--slug` is derived from `--title` when omitted. Every command that returns data
accepts `--json` for raw JSON output; on commands that print JSON anyway, such as
`zensu features get`, it only adds the JSON error line described under
[Errors](#errors). The `auth`, `meta` and `completion` commands and the commands
whose API call returns no data, such as `zensu roadmap delete`, have no `--json`.

The paginated list commands (`products list`, `features list`,
`subfeatures list`, `dependencies list --product`, `ghost dependencies`,
`journeys list`, `journeys steps`, `tiers list`, `roadmap list`, `mocks list`, `wiki list`) read
every page, 100 items per request, so the table and the `--json` output are not cut off after the first
page. With `--json` they print one envelope for the whole list,
`{"data": [...], "total": N, "page": 1, "perPage": N}`, with all N items in
`data`. `features list --status` filters on the status shown in the STATUS
column. The CLI compares the number of items it received with the server's
total. If it received fewer, because pages overlapped or shifted while they
were read, it reads the list once more; if the second read is still short, the
command fails instead of printing a partial list. A change made while the list
is read can still go unnoticed, for example when one item is deleted and
another one is added at the same time. With `--json`, the other list commands
print the server's plain JSON array, and `dependencies list <feature>` prints
one object with `depends_on`, `required_by` and `truncated`. `ghost candidates` reads every page as
well, 100 candidates per request, and prints all candidates of the scan as one
plain JSON array, ordered by confidence. An older server answers
`ghost candidates` with a plain JSON array instead of the envelope. The command
then asks it for up to 200 candidates, the most a scan can hold, and prints
that array unchanged.
An older server answers `wiki list` with a plain JSON array of at most 50
pages instead of the envelope. The command then prints the table as before, or
that array unchanged with `--json`, and warns on stderr when the array holds
exactly 50 pages, because later pages may be missing.

### Dependencies between features

`zensu dependencies` (alias `deps`) reads and maintains the declared dependencies between the
features of one product. A dependency says that one feature, the dependent, depends on another,
the prerequisite. Its kind is `requires` when the dependent does not work without the
prerequisite, and `uses` when it also works without it. A `requires` dependency is blocking
while its prerequisite is not released.

```bash
zensu dependencies list ZEN-12                   # what ZEN-12 depends on, and what depends on it
zensu dependencies add ZEN-12 --on ZEN-7 --kind requires --note "reads the session cookie"
zensu dependencies update ZEN-12 <dependency-id> --kind uses
zensu dependencies remove ZEN-12 <dependency-id>
zensu dependencies list --product <product-id>   # every dependency of the product
```

A feature is named by its UUID or by its `KEY-N` reference. `list` prints one row per dependency:
its direction (`depends on` or `required by`), the kind, the other feature with its status,
whether the dependency is blocking, its source, the dependency id that `update` and `remove`
take, and the note. `add` names the dependent first and the prerequisite with `--on`; without
`--kind` the dependency is a `requires` one. `--note-file <path>` reads the note from a file, or
from stdin with `-`, and `update --note ""` clears it. `update` and `remove` reach a dependency
through either of its two features.

The server returns at most 500 dependencies per direction of one feature. When it cut the list
off, the command prints a `warning:` line on stderr after the table, and `--json` carries
`"truncated": true`; `list --product` reads every dependency of the product page by page.

The server refuses a dependency that exists already, one of a feature on itself, one between a
feature and its own sub-feature in either direction, a prerequisite of another product, and a
`requires` dependency that would close a cycle of `requires` dependencies; a `uses` dependency
may close one. The error line ends with the status and the code, such as
`(status 409, code dependency_exists)`, and the cycle error names the cycle:
`error: this dependency would close a cycle of requires dependencies: ZEN-7 requires ZEN-9 requires ZEN-12 requires ZEN-7 (status 409, code dependency_cycle)`.
The commands need Zensu backend v0.129.0 or later.

### Dependencies from a ghost scan

A ghost scan can report the dependencies between features that an analysis of the code found, next
to its candidates or alone. A person reviews them like the candidates, and the apply adds the
approved ones to the product:

```bash
zensu ghost scan --product <product-id> --candidates-file candidates.json --dependencies-file dependencies.json
zensu ghost dependencies <scan-id> --product <product-id>   # both slugs, review status, confidence, id, evidence
zensu ghost batch <scan-id> --product <product-id> \
  --approve-ids '["<candidate-id>"]' --approve-dependency-ids '["<dependency-id>"]'
zensu ghost apply <scan-id> --product <product-id> --enrich-existing
```

`dependencies.json` holds one object per dependency. A slug names a candidate of the same scan or an
active feature of the product, and `kind` is `requires` (the default) or `uses`:

```json
[
  {
    "dependentSlug": "checkout",
    "prerequisiteSlug": "payments",
    "kind": "requires",
    "confidenceScore": 0.9,
    "evidence": "src/checkout.go:12 calls payments.Charge"
  }
]
```

`ghost batch` reviews candidates and dependencies in two requests that share no transaction. When the
second one fails, the command exits `1` and its error says what is saved already. `ghost apply` prints
how many dependencies it created, how many the product had already and how many it skipped, with one
`warning:` line on stderr for each skipped one. It takes everything that is approved and completes the
scan, even when candidates or dependencies are still undecided, so finish the review first. From
backend v0.136.0 on it can consist of dependencies alone, and on a partly applied scan with nothing
approved left it only completes the scan.

Somebody else may approve more while you read. To apply only what you have seen, name it: the ids of
every approved candidate that has no feature yet, and of every approved dependency that is not applied
yet:

```bash
zensu ghost apply <scan-id> --product <product-id> --enrich-existing \
  --expect-candidate-ids '["<candidate-id>"]' --expect-dependency-ids '["<dependency-id>"]'
```

If the lists do not match what waits for the apply, for example because somebody approved more or
withdrew an approval, nothing is applied and the command fails with the code `scan_changed`. The two
flags go together, and `[]` stands for none. They need a Zensu backend newer than v0.137.0; against an
older one the command applies nothing and fails, and the JSON error line carries the code `unsupported`.

Dependencies of a scan need Zensu backend v0.136.0 or later. An older server stores the candidates and
drops the dependencies: the command says so in a `warning:` line on stderr, and with `--json` the
response has no `dependenciesTotal`. There, a scan of dependencies alone, `ghost dependencies` and the
dependency ids of `ghost batch` fail, and the JSON error line carries the code `unsupported`.

## Use in CI

`zensu ci` uploads what a pipeline knows to Zensu: the commits whose messages reference
a feature, such as `[ZEN-42]`, the pull request, and per-file coverage from an Istanbul
`json-summary` report. Create the key in the web app under Settings → API keys with the
**CI pipeline** profile (scope `ci`; keys with the `write` scope work too) and store it
as a CI secret.

### GitHub Actions

```yaml
on:
  push:
    branches: [main]
  pull_request:
    types: [opened, synchronize, reopened, closed]

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@<commit-sha> # v7.0.1
        with:
          fetch-depth: 0
      - run: npm ci && npm test
      - uses: MKITConsulting/zensu-cli/actions/coverage@<commit-sha> # v0.25.0
        with:
          api-key: ${{ secrets.ZENSU_API_KEY }}
          api-url: ${{ vars.ZENSU_API_URL }}
          product-id: ${{ vars.ZENSU_PRODUCT_ID }}
          coverage-file: coverage/coverage-summary.json
```

The test step must write an Istanbul json-summary report, as Vitest and Jest do with the
`json-summary` coverage reporter. Pin the action by the commit SHA of a release tag, with
the tag as a comment, so Dependabot updates both together. The action installs the CLI release of its own
version with this repository's `install.sh` (`install.ps1` on Windows) and requires its signature, then runs
`zensu ci commits`, `zensu ci pull-request` on `pull_request` events and
`zensu ci coverage` when `coverage-file` is set. A failed commit link fails the job,
but the pull request and coverage uploads still run. Zensu learns that a pull request
was merged or closed only from a `pull_request` event of type `closed`, which GitHub
does not send by default, so list the types as above. The key reaches the CLI only on
stdin (`--api-key-stdin`); inputs reach the steps only through their environment. On a
pull request from a fork the secret is empty, so the action prints a notice and uploads
nothing. Check out with `fetch-depth: 0`: a shallow checkout covers only the commits
it holds and warns.

Inputs:

- `api-key` (required): key with the `ci` scope, from a secret.
- `api-url` (required): Zensu API base URL.
- `product-id` (required): product UUID.
- `coverage-file`: Istanbul json-summary report; without it the action only links
  commits and the pull request.
- `coverage-format`: format of the report, `json-summary` (the default and the only one).
- `root`: directory the report's paths are made relative to, such as a package of a
  monorepo; defaults to the workspace, or to `working-directory` when that is set.
- `working-directory`: checked-out repository the uploads run in, such as the `path`
  of an `actions/checkout` step; `coverage-file` and `root` resolve against it.
  Defaults to the workspace.
- `version`: CLI release to install; defaults to the release of the action.
- `release-url`: mirror of the release downloads (`<url>/<tag>/<asset>`) for runners
  without access to GitHub; defaults to the GitHub releases.

The action runs on Linux, macOS and Windows runners; Windows runners need the action at
v0.24.0 or later. On Linux and macOS it needs bash,
git, curl or wget, tar, `sha256sum` or `shasum` and OpenSSL 3. On Windows it runs
`install.ps1` from Git Bash with PowerShell 7 (`pwsh`, else Windows PowerShell 5.1), needs
git and OpenSSL 3 (on the `PATH`, or the one Git for Windows bundles) and leaves the
runner's user `PATH` unchanged. GitHub-hosted runners have all of them. Every runner
also needs a checkout of the repository for the commit links.

### GitLab and other CI

Install the CLI with the install script and pipe the key into `--api-key-stdin`, which
keeps it off the command line and off the disk and leaves any stored login alone. The
API host must come from `--api-url` or `ZENSU_API_URL`; the key is never sent to the
built-in default. For GitLab, fetch the whole history (`GIT_DEPTH: 0`) so the range
resolves. In a merge request pipeline this job links the merge request and its commits;
in a branch pipeline, where the `CI_MERGE_REQUEST_*` variables are unset, it links the
pushed commits:

```yaml
zensu:
  variables:
    GIT_DEPTH: "0"
    ZENSU_API_URL: https://api.zensu.dev
  script:
    - npm ci && npm test
    - curl -fsSL https://zensu.dev/install.sh | ZENSU_REQUIRE_SIGNATURE=1 sh
    - |
      if [ -n "${CI_MERGE_REQUEST_IID:-}" ]; then
        printf '%s' "$ZENSU_API_KEY" | zensu ci commits --product "$ZENSU_PRODUCT_ID" --api-key-stdin \
          --range "$CI_MERGE_REQUEST_DIFF_BASE_SHA..$CI_COMMIT_SHA"
        printf '%s' "$ZENSU_API_KEY" | zensu ci pull-request --product "$ZENSU_PRODUCT_ID" --api-key-stdin \
          --number "$CI_MERGE_REQUEST_IID" --title "$CI_MERGE_REQUEST_TITLE" --status open \
          --url "$CI_MERGE_REQUEST_PROJECT_URL/-/merge_requests/$CI_MERGE_REQUEST_IID"
      elif [ -n "${CI_COMMIT_BEFORE_SHA:-}" ] && [ "$CI_COMMIT_BEFORE_SHA" != 0000000000000000000000000000000000000000 ]; then
        printf '%s' "$ZENSU_API_KEY" | zensu ci commits --product "$ZENSU_PRODUCT_ID" --api-key-stdin \
          --range "$CI_COMMIT_BEFORE_SHA..$CI_COMMIT_SHA"
      else
        printf '%s' "$ZENSU_API_KEY" | zensu ci commits --product "$ZENSU_PRODUCT_ID" --api-key-stdin
      fi
    - printf '%s' "$ZENSU_API_KEY" | zensu ci coverage --product "$ZENSU_PRODUCT_ID" --api-key-stdin --file coverage/coverage-summary.json --ci-run-url "$CI_JOB_URL"
```

Without `--api-key-stdin` the commands use the stored login, so
`zensu auth login --with-token -` with a CI pipeline key works too. Coverage paths are
made relative to `--root` (default: the git top-level) and keep forward slashes; a
report without files uploads nothing, and more than 10,000 files fail, because each
upload replaces every feature's coverage sum. `--json` prints the API's answer;
`zensu ci commits` merges the answers of its batches into one `{processed, links}`
object, and a selection without commits or files prints that empty answer without
calling the API.

## Errors

A failed command exits with status `1` and reports the failure on stderr. Scripts and agent
harnesses can rely on the format below.

The first line is `error: <message>`. When the Zensu API refuses a request, the message ends
with the HTTP status and the API's error code:

```text
error: the order is held by another attempt or its lease expired; stop without further forge writes (status 409, code stale_attempt)
```

- Without a code the suffix is `(status 409)`. The CLI prints a code only when it matches
  `^[a-z][a-z0-9_]{0,63}$` and treats any other value as absent.
- A response without a JSON `message` prints `error: request failed (status 502): <body excerpt>`,
  under the same suffix rule: `error: request failed (status 409, code stale_attempt): <body excerpt>`.
- A command can add context around the API's message, for example
  `error: item 3: create feature "Checkout": feature with this slug already exists (status 409, code conflict); created before the failure: …`.
- The message can span several lines.

With `--json`, stderr ends with exactly one more line, written after the `error:` line:

```text
{"error":{"status":409,"code":"stale_attempt","message":"the order is held by another attempt or its lease expired; stop without further forge writes"}}
```

`message` is the error text without the status suffix, including any context the command added.
`status` and `code` are left out when they are absent, so a network, flag or validation error
carries only `message`. The line follows the `--json` flag, not a command's default output:
commands that print JSON by default, such as `zensu work get` and `zensu features get`, add the
JSON error line only with `--json`. A flag
error gets the line too when `--json` is on the command line, even after the flag that failed.
Prefer this line for machine reading, because the message in the `error:` line comes from the
server.

The update notice (see [Updates](#updates)) never appears when stderr is not a terminal. In a
terminal it is printed before the `error:` line, so the JSON line always stays last.

With `--github`, the `zensu ci` commands print the error line as `::error::<message>` and each
warning as `::warning::<message>` instead of `error:` and `warning:`, with `%`, CR and LF
encoded as `%25`, `%0D` and `%0A`, so GitHub Actions shows them as annotations; the JSON line
still follows with `--json`. Text from the server never starts a line, and without `--github`
no line starts with `::`.

## Shell completion

`zensu` generates completion scripts via `zensu completion <bash|zsh|fish|powershell>`.
Each shell needs its completion system enabled *before* the script is installed —
on macOS the default zsh ships with completion **disabled**, which is the usual
reason `zensu <TAB>` does nothing.

**zsh** — do all three steps (step 1 is the one most setups are missing):

```zsh
# 1) enable completion once (skip if ~/.zshrc already calls compinit)
echo 'autoload -Uz compinit; compinit' >> ~/.zshrc

# 2) install the completion
zensu completion zsh > "$(brew --prefix)/share/zsh/site-functions/_zensu"

# 3) restart the shell
exec zsh
```

Completions still missing? Clear the stale cache: `rm -f ~/.zcompdump*; exec zsh`.

**bash** (needs the `bash-completion` package):

```bash
echo 'source <(zensu completion bash)' >> ~/.bashrc
```

**fish**:

```fish
zensu completion fish > ~/.config/fish/completions/zensu.fish
```

**PowerShell** (Windows) — append to your profile:

```powershell
zensu completion powershell >> $PROFILE
```

Run `zensu completion <shell> --help` for the full per-shell instructions.

## Agent skill

[`skills/zensu/`](skills/zensu/) contains a standalone agent skill that teaches
AI coding agents how to drive Zensu through this CLI — feature tracking, status
transitions, security reviews, release gates, ghost scans, pulse sessions, and
doc generation. It is plain Markdown in the `SKILL.md` format: it requires only
the `zensu` binary, no agent plugin, and works with any agent that loads
skills (Claude Code, and any other host that supports the format).

```bash
# Claude Code (personal skills)
mkdir -p ~/.claude/skills
cp -r skills/zensu ~/.claude/skills/zensu

# or per project
mkdir -p .claude/skills
cp -r skills/zensu .claude/skills/zensu
```

If you use Claude Code with the full
[zensu-claude-code](https://github.com/MKITConsulting/zensu-claude-code)
plugin, skip this — the plugin ships richer `/zensu:*` skills, agents, and
hooks.

## Configuration precedence

API base URL: `--api-url` flag → `ZENSU_API_URL` → stored host → `https://api.zensu.dev`.

Work order sessions: `ZENSU_SESSION_TOKEN` holds the order-scoped `zst_…` token of a claim. When
it is set, every command authenticates with it and ignores the stored login. The API base URL
resolves as above but must be explicit: a session token is never sent to the built-in default
host, so set `--api-url`, `ZENSU_API_URL` or a stored host. Inside a session `zensu auth token`
refuses and `zensu auth status` reports the session.

Human gates: drafting (`zensu plan push`, `zensu work create`) needs a signed-in person, and every
decision needs the browser login of `zensu auth login`: `zensu work
approve|requeue|cancel|confirm-merge|answer|overturn`, `zensu work policy set`, `zensu work
repositories add|update|remove`, `zensu plan approve|finalize|abandon|confirm-merge` and
`zensu plan followup accept|dismiss`. API keys, agent keys and MCP clients get `403`. A CLI login
from before the release that added the `azp` claim is refused at decisions until you run
`zensu auth login` again.

OAuth endpoint discovery: the CLI reads `/.well-known/oauth-authorization-server` from the API
host and, by default, honours the endpoints it names only when they sit on that same host —
port and case normalised. The token endpoint receives your refresh token, so a discovery
document must not be able to move it to a host you never named. Redirects during discovery and
during the login exchange are refused for the same reason.

Separate auth host: `ZENSU_TRUSTED_AUTH_HOSTS` is a comma-separated list of additional hosts
whose discovered endpoints are accepted, for a deployment whose issuer really is a different
host. Naming a host here does not waive the HTTPS requirement — an `https` API URL still
refuses an `http` endpoint. Unset means no host beyond the API host is trusted.

Mock upload size: `ZENSU_MAX_UPLOAD_BYTES` → `33554432` (32 MiB). Raise it for a deployment
whose server accepts larger design mocks. The value is capped at 536870912 (512 MiB), because
the CLI assembles the whole multipart body in memory before sending it. An unparseable or
non-positive value falls back to the 32 MiB default.

Response size: `ZENSU_MAX_RESPONSE_BYTES` → `67108864` (64 MiB), capped at 536870912 (512 MiB).
This bounds every API response read through a `zensu` subcommand — not only `mocks get --raw` —
so a peer cannot drive the process out of memory by streaming. It does not reach the OAuth
token and endpoint-discovery requests, which read their own responses. It is deliberately
separate from the upload knob: raising what you may upload should not raise how much a server
may make you hold.

## License

[Apache License 2.0](LICENSE).


### Work capture metadata

`zensu ai-work start --id <uuid> --title <objective> --product <product-uuid>` declares source `cli`, the
installed CLI version and run kind `work`. Explicit validation/demo/probe goals
use `--run-kind test`; implementing tests for a product remains normal work.
Plugins supply `--source` (`codex`, `claude_code`, `antigravity`, `copilot`, `kiro`)
and `--source-version` from their package. These are client declarations, not
verified host identity. Keep source/version/purpose stable when retrying a start.
Update the backend first; old servers reject the metadata fields visibly.
Historical plugin receipts use the hidden `--legacy-metadata` compatibility flag
to replay unchanged declarations without inventing origin or purpose. It cannot
be combined with metadata flags. Classification corrections and acceptance stay
in the authenticated web UI. Tests are excluded from default analytics; all
booked credits remain separately unfiltered because there is no run-cost linkage.

### Task-description context discovery

`zensu knowledge context-search --query "Fix account login" --json` returns up to five distinct feature candidates with canonical feature/product IDs and bounded excerpts. It performs one organization-scoped search and at most five feature-item reads, creates no context receipt, and never selects by search score. The agent matches the task and repository/product scope, asks when ambiguous, then calls `knowledge context-pack <feature-id> --agent <host>` and correlates required source reads with `--context-load`. Optional `--product <UUID>` filters the bounded candidates; no matches do not prove absence. The query is sent to the configured backend, whose knowledge search ranks by full-text keyword match unless the server has an embedding model configured (then hybrid, falling back to full-text when the embedding endpoint fails); no answer is generated.


### Result review context

`zensu ai-work submit <work-id> --event-id <uuid> --expected-version <version>
--artifact <immutable-reference> --criteria-version <version> --review-file review.json`
submits authored review content for the exact result. Keep the event ID and the
file contents unchanged on retry. The optional UTF-8 JSON file is at most 32 KiB:

```json
{
  "summary": "Implemented the review dialog.",
  "artifactUrl": "https://git.example.test/team/repo/commit/0123456789012345678901234567890123456789",
  "acceptanceCriteria": [{"text": "Shows implementation and evidence", "status": "met"}],
  "evidence": [{"label": "Tests", "description": "18 focused tests passed locally"}],
  "limitations": "Manual production verification pending"
}
```

Optional `artifactUrl` links the exact submitted artifact in its source system.
Use the immutable commit/document URL, including for self-hosted systems; never a
branch URL. It has the same 2000-character HTTP(S), no-credentials constraints as
evidence links. It is explicit report content, not collected from Git remotes.
Upgrade the backend before sending this field; older servers reject it. Changing
the URL creates a new report version rather than rewriting accepted history.

Criteria statuses are reported `met`, `not_met` or `not_checked`, not human
acceptance. Evidence may include an HTTP(S) `url` without embedded credentials;
each item needs a URL or description. The server bounds and validates content:
summary/limitations 4000 characters each, at most 20 criteria (1000 characters)
and 20 evidence items (200-character label, 2000-character URL/description).
No file is discovered automatically; submit only content authorized for the
selected API host. Unknown fields, malformed or oversized files fail locally.
Deploy the backend's reviewDetails support before using the flag. Legacy calls
without a file remain valid, with missing context visible in the web dialog.
Changing the report requires a new event ID and a fresh human decision.

### Confirmed AI-work product binding

After the user explicitly confirms the product for this repository:

```bash
zensu ai-work bind --product <product-uuid> --confirm
zensu ai-work context --feature <feature-uuid>
zensu ai-work start --id <goal-uuid> --title <objective> --feature <feature-uuid>
```

The private binding lives under the Git common directory and applies to its
worktrees. It binds API URL, personal OAuth account, organization, product and an
origin fingerprint. No credentials or remote URL are stored. Each automatic start
and plugin checkpoint revalidates it; changed account/host/origin/product access
fails closed. A missing binding returns `ready=false`, `workScope=unassigned` and
creates no work. Git repositories without an origin cannot bind automatic capture.
A malformed binding requires inspection and removal of that private binding file
before explicit re-confirmation; never edit session receipts to bypass a conflict.

Each goal requires an explicitly selected `--feature <uuid>`; the server derives
its product. Optional `--feature-revision <uuid>` must belong to that feature.
For product maintenance, explicitly use `--maintenance-reason <reason>` instead.
A repository binding alone never selects a feature. Missing goal scope blocks
capture, not development. Manual starts may specify `--product <uuid>` together
with the feature or maintenance reason. Plugin sources must match the
confirmed binding. Only explicitly requested cross-product goals may use
`--cross-product-reason <reason>` (1–500 characters), without a product or Work
Order. This is a per-goal choice, never a saved default. `context --cross-product`
reads the current authenticated identity without creating work or a binding.
The backend rejects unassigned new starts; old exact retries remain idempotent.
Existing unassigned history is shown separately in the web UI and cannot receive
new automatic submissions. Upgrade the backend before this CLI and the plugins.

### Work progress and status

`zensu ai-work report` reports progress facts for a piece of captured work, and
`zensu ai-work status` reads the status the server derives from them, from CI,
the forge and a person's decisions. Both use the personal OAuth login and only
answer the work's owner. The server needs backend v0.120.0 or later.

```bash
zensu ai-work start --id <goal-uuid> --title <objective> --feature <feature-uuid> --task <task-uuid>
zensu ai-work report --session <capture-key> --kind segment_started --phase implement
zensu ai-work report --session <capture-key> --kind step_progress --done 3 --total 8 --label "Wire the status list"
zensu ai-work report <work-uuid> --session <capture-key> --batch < facts.jsonl
zensu ai-work status <work-uuid>
zensu ai-work status --session <capture-key>
```

`--task` on `start` names the task the goal works on. The server stores it when
the task belongs to the goal's feature or product and refuses it otherwise;
keep it unchanged when retrying the start. A cross-product goal cannot name one.

A fact has one of eighteen kinds (`session_started`, `segment_started`,
`step_progress`, `review_round_ended`, `evidence_reported`, `blocked`, `signal`,
`work_ended` and others; `zensu ai-work report --help` lists them with their
flags) and takes only closed values, counts and one-line labels of at most 120
characters. No prompt, answer, question text, command, code, diff or file path
has a field. `--session` is the exact capture key the plugin supplies; it names
the reporting session and is never sent. Without a work id the work is the one
this worktree's capture receipt of that session names. `--batch` reads up to 100
facts from stdin, one JSON object per line: `{"kind":"...","payload":{...}}`.

A queue under `<git-dir>/zensu-ai-work-v1/progress/` owns the event ids. It sends
one request at a time per work, repeats an unanswered batch unchanged, merges
the `signal` facts of a session to one per minute and keeps what it could not
send within `--timeout` (8s by default) for the next call. A call that delivered
its own facts also sends what another work of the worktree left behind. Apart
from the `unsupported` verdict, only an answer that carries one of the API's
error codes drops a fact or refuses the work; any other answer keeps the batch.
The command prints a JSON result and exits 0 for each of its outcomes:

- `sent`: everything queued reached the server; facts it refused for good are
  listed in `dropped`.
- `queued`: facts wait for the next call; `reason` says why (`network`,
  `timeout`, `server_error`, `busy`, `backoff` or `rate_limited`).
- `merged`: the signal waits in its session's one-per-minute slot.
- `unsupported`: the server has no progress route yet; nothing is kept.
- `skipped`: the receipt allows no report: no active goal, capture paused, a
  legacy or unreadable receipt, or another API host.

Exit code 1 is left to invalid input, a missing personal login, a local failure
such as a missing Git worktree and a refusal of the whole work. A fact is a
session's statement: it never confirms a station and never accepts a result.
`status` prints the server's answer: nine stations with their
state and source, the current station, whose turn it is and why, the last
signal, what the sessions reported and the newest facts. Against a server
without the status route it fails with the error code `unsupported`.

CLI setup and troubleshooting: [Install or update the CLI, including `zensu update` and older-version recovery](docs/cli-install-update.md).

Command contract for documentation checks: [docs/commands.json](docs/commands.json), described in [docs/commands.md](docs/commands.md).
