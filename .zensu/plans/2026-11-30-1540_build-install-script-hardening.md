# Zensu Plan: Install script hardening (PR #58 follow-ups)

<!--
Authoring rules — this file is written to be COMMITTED. Consuming repos keep
.zensu/plans/ as an audit trail and may later open-source the repository.
  * English only, whatever language the session is conducted in.
  * No absolute paths: name files by their repo-root-relative path. The
    PostToolUse redactor (hooks/post-artifact-redact.sh) rewrites the roots it
    recognizes into <project> / ~ / <home>, but it cannot recognize a customer
    name, an internal hostname, or a credential pasted into the Context section.
-->

## Context
Specification (zensu-cli worktree on branch `claude/trusting-robinson-43e746`, the head branch of the open PR #58, at `7832b01`):

Repository: MKITConsulting/zensu-cli (public). Work in the current worktree on branch claude/trusting-robinson-43e746, the head branch of the open PR #58 (install.ps1 Ed25519 signature parity). The changes land as new commits on PR #58, whose body is updated afterwards. They are the two suggestions the #58 review deferred and one gap its self-review found.

What to build:
1. install.ps1 TLS setting. Today the script saves [Net.ServicePointManager]::SecurityProtocol, sets it to the saved value OR Tls12 for the run and restores it in a finally block. When the saved value is SystemDefault (0), the OR yields Tls12 alone, so Windows PowerShell 5.1 loses the OS-chosen protocols (TLS 1.3 included) for the run. New behaviour: a saved SystemDefault stays unchanged during the run; any other saved value gets Tls12 added as now; the saved value is restored afterwards in every case. Put the decision in a small function so a test can check it in isolation under both PowerShell 7 and Windows PowerShell 5.1.
2. install.sh latest rule. One helper decides whether the latest release is requested (ZENSU_VERSION unset, empty or exactly latest), used by resolve_version and verify_signature, mirroring Test-LatestRequested in install.ps1, instead of verify_signature repeating the check inline.
3. Tests. TestActionInstall_AnUnsignedLatestReleaseAlwaysFails (internal/ciaction/install_test.go) and TestInstallPS1_AnUnsignedLatestReleaseAlwaysFails (internal/ciaction/install_ps1_test.go) run with ZENSU_VERSION unset and with ZENSU_VERSION=latest. TestActionInstall_AMissingVerifierFailsOnlyWhenRequired gains a case for a ZENSU_OPENSSL path that does not exist, as the install.ps1 twin test has.

Acceptance criteria as specified:
- AC-001: under both PowerShell 7 and Windows PowerShell 5.1, the install.ps1 protocol decision returns SystemDefault unchanged for SystemDefault and returns the saved value with Tls12 added for any other value (for example Ssl3, Tls).
- AC-002: after an install.ps1 run through Invoke-Expression, the caller's SecurityProtocol equals its value before the run, both when it was SystemDefault and when it was an explicit value without Tls12.
- AC-003: install.sh and install.ps1 refuse an unsigned release resolved as latest with the existing latest-release message, both with ZENSU_VERSION unset and with ZENSU_VERSION=latest, for ZENSU_REQUIRE_SIGNATURE empty, 0 and 1; the archive is never requested.
- AC-004: install.sh with a ZENSU_OPENSSL path that does not exist counts as no verifier: with ZENSU_REQUIRE_SIGNATURE=1 it stops with the verifier message, with 0 it installs after the note.
- AC-005: every other behaviour of both scripts stays unchanged: the existing install, signature, checksum, version and mirror tests still pass, and the latest-release and legacy rules and all messages are as before.

Constraints: conventional commits; no Claude attribution or watermark in commits or PR text; no code comments; no git stash; English only; the repository is public, so commit and PR text name no private monorepo paths; never merge, tag or release; committing, pushing this branch and updating PR #58 are routine; run go vet ./... and GOOS=windows go vet ./... after the change; run PowerShell only through the Go tests; Windows-only behaviour is proven by the windows-latest CI job of PR #58.

Planning note: this machine runs PowerShell 7 but not Windows PowerShell 5.1. AC-001 below is therefore the PowerShell 7 half of the specified criterion. FR-001 carries the Windows PowerShell 5.1 half: the same tests run under every PowerShell on the machine, so the windows-latest CI job checks them under both shells, as the approved follow-up brief asked ("done" there meant a green CI including the windows-latest job).

**Approach**: Vanilla implementation (strict TDD discipline not in effect for this chain) | **Tech Stack**: Go 1.25 (tests), POSIX sh (`install.sh`), PowerShell 5.1 and 7 (`install.ps1`) | **Coverage**: `go test -cover` @ 90% lines (default-90%); not applicable when no non-test Go file changes

## Requirements
| ID | Requirement | Source |
|----|-------------|--------|
| AC-001 | Under PowerShell 7, the `Get-DownloadProtocol` decision in `install.ps1` returns SystemDefault unchanged and returns every other value with Tls12 added: Ssl3, Tls gives Ssl3, Tls, Tls12; Tls11 gives Tls11, Tls12; Tls12 stays Tls12; Tls13 gives Tls12, Tls13 | spec (PowerShell 7 half; see FR-001) |
| AC-002 | After an `install.ps1` run through Invoke-Expression, failing or succeeding, the caller's SecurityProtocol equals its value before the run, both when it was SystemDefault and when it was Tls11 alone | spec |
| AC-003 | `install.sh` and `install.ps1` refuse an unsigned release resolved as latest with the existing latest-release message, with ZENSU_VERSION unset and with ZENSU_VERSION=latest, for ZENSU_REQUIRE_SIGNATURE empty, 0 and 1; the archive is never requested | spec |
| AC-004 | `install.sh` with a ZENSU_OPENSSL path that does not exist counts as no verifier: with ZENSU_REQUIRE_SIGNATURE=1 it stops with "error: verifying the release signature needs OpenSSL 3 or later with Ed25519 support; install it or set ZENSU_OPENSSL to its path", with 0 it installs after the note "Note: OpenSSL 3 or later with Ed25519 support was not found, so the release signature was not checked; set ZENSU_REQUIRE_SIGNATURE=1 to require it." | spec |
| AC-005 | Every other behaviour of both scripts is unchanged: the existing install, signature, checksum, version and mirror tests pass, and the latest-release and legacy rules and all messages are as before | spec |
| FR-001 | The new and changed `install.ps1` tests run under every PowerShell the machine has (`eachPowerShell`), so the windows-latest CI job of PR #58 checks AC-001 and AC-002 under Windows PowerShell 5.1 as well as PowerShell 7 | spec (Windows PowerShell 5.1 half of AC-001) |
| FR-002 | `install.sh` decides whether the latest release is requested in one helper, used by `resolve_version` and `verify_signature`, mirroring `Test-LatestRequested` in `install.ps1` | spec |

## Preconditions
| Name | Type | Verification | Status | Decision |
|------|------|--------------|--------|----------|
| PowerShell 7 (`pwsh`) | CLI | `command -v pwsh` | present (7.7.0) | — |
| OpenSSL 3 or later | CLI | `openssl version` | present (OpenSSL 4.1.0) | — |
| Go toolchain | CLI | `command -v go` | present (go.mod: go 1.25.5) | — |
| sh, bash, curl, tar | CLI | `command -v sh bash curl tar` | present | — |
| Acceptance driver for AC-001 to AC-005 | driver | `cli`: `go test` checks through the evidence runner | present | — |
| Acceptance observability of AC-001 to AC-005 | observability | loopback fake releases and repository files only; no credentials, account or non-loopback host | present | — |

## Cross-Layer Value Flow Pairings
(Per Principle 2 — Cross-Layer Value Flow Pairing. Omit table body if no pairings; keep the heading so Phase 6 audit can detect absence vs zero rows.)

| Feature Step | New Value | Unchanged Layer (file / module) | Characterization Step | Seam Asserted |
|--------------|-----------|---------------------------------|------------------------|----------------|

## Status Legend
| [ ] Not started | [R] RED test | [I] Implemented | [G] GREEN | [RF] Refactored | [!] Blocked | [W] Wired |

## Steps
| Step | Type | Description | Test File | Depends On | Status | Attempts | Covers |
|------|------|-------------|-----------|------------|--------|----------|--------|
| S1 | Feature | `install.ps1` keeps a SystemDefault TLS setting through `Get-DownloadProtocol`; protocol and caller-session tests | `internal/ciaction/install_ps1_test.go` | — | [I] | 1 | AC-001, AC-002, AC-005, FR-001 |
| S2 | Refactor | `install.sh` shared latest check; unsigned-latest tests with ZENSU_VERSION unset and latest in both scripts | `internal/ciaction/install_test.go`, `internal/ciaction/install_ps1_test.go` | — | [I] | 1 | AC-003, AC-005, FR-002 |
| S3 | Test | `install.sh` verifier test covers a ZENSU_OPENSSL path that does not exist | `internal/ciaction/install_test.go` | — | [I] | 1 | AC-004 |

### Step S1 — install.ps1 keeps a SystemDefault TLS setting
- **Covers**: AC-001, AC-002, AC-005, FR-001
- **Change**: a `Get-DownloadProtocol` function returns SystemDefault unchanged and any other value with Tls12 added; the closing block sets the result for the run and restores the saved value in `finally`. A new test extracts the function from `install.ps1` with the PowerShell parser and checks its results; the Invoke-Expression test runs with the caller set to SystemDefault and to Tls11 and checks the caller's value afterwards.

### Step S2 — install.sh shared latest check
- **Covers**: AC-003, AC-005, FR-002
- **Change**: a `latest_requested` helper in `install.sh`, used by `resolve_version` and `verify_signature`; both unsigned-latest tests loop over ZENSU_VERSION unset and `latest`.

### Step S3 — install.sh verifier test with a missing path
- **Covers**: AC-004
- **Change**: `TestActionInstall_AMissingVerifierFailsOnlyWhenRequired` gains a "missing path" case.

**Checkpoint**: `go test -race -count=1 ./internal/ciaction/ ./internal/update/` over this phase's changed files and the suites that import or invoke them + `go vet ./... && GOOS=windows go vet ./... && test -z "$(gofmt -l internal cmd)"` pass (the full suite runs in the Phase 6 audit, not here — unless the Phase 5 fallback fires)

## Final Verification
- All test suites pass, and the full suite is recorded green on the final tree by the evidence runner (`--evidence-run --scope full`)
- Coverage report generated for changed files (threshold: 90% lines), or n/a when no non-test Go file changes
- Every active `AC-###` criterion verified live on the final tree (`/zensu:verify-feature --chain`, one `--acceptance-record` per criterion); a dropped criterion keeps its row, marked `(deprecated) <text>`
- Every `## Manual Acceptance` row carries the user's consent, and its check is carried into the chain-end report's `## Open` for a person to run before release
