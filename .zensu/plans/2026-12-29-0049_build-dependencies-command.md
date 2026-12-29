# Zensu Plan: `zensu dependencies` command group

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
Spec (CLI-1 of the initiative ZEN-340 "Feature dependencies", handed to this session as a brief by the session that coordinates the initiative):

> Build a new command group `zensu dependencies` (alias `deps`) in `internal/cmd/`, following the pattern of `internal/cmd/subfeatures.go`, to read, add, change and remove the declared dependencies between features: `dependencies list [feature] [--product] [--json]`, `dependencies add [feature] --on <feature> [--kind] [--note|--note-file]`, `dependencies update` and `dependencies remove`. The output shows both directions, the kind and whether a prerequisite blocks, and says when the server truncated. Server errors are printed with their code, a cycle with its path. Tests against the fake API for every command, including the error cases and the truncated list. Docs: `skills/zensu/SKILL.md`, `skills/zensu/reference.md`, `README.md` and `docs/commands.json`. Follow the repo's patterns for flags, ids, `--json` and free text from files. Writing commands are checked only against the fake API or a locally started server, never against production.

The delivery route was not asked: the session runs unattended from another session's brief, which named no route, so the plugin's no-answer default (this workflow) applies.

Discovery, read on `0181194` (main after #65):

- Server contract, read from the backend handler on the monorepo's `main` through the GitHub API on 2026-12-29 (live since backend v0.129.0):
  - `GET /api/features/<id>/dependencies` answers `{depends_on, required_by, truncated}`. Each row carries `id`, `dependent_feature_id`, `prerequisite_feature_id`, `kind`, `note` (or null), `source` (`manual` or `ghost_scan`), `ghost_scan_id`, `blocking`, `created_at`, `updated_at` and `feature`, the feature at the other end: `id`, `ref` (`KEY-N`), `slug`, `number`, `title`, `status`, `lifecycle`. A direction holds at most 500 rows; more sets `truncated`. `blocking` is true while a `requires` prerequisite is not released; in a `required_by` row it says that this feature blocks the listed one.
  - `POST /api/features/<id>/dependencies` takes `{dependsOnFeatureId, kind?, note?}` and answers 201 with the new row. `kind` defaults to `requires`. Refusals: 409 `dependency_exists`, 409 `dependency_cycle`, 409 `dependency_limit_reached`, 404 `dependency_prerequisite_not_found`, 400 `dependency_self`, `dependency_parent_child`, `dependency_cross_product`, `dependency_kind_invalid`, `dependency_note_invalid`.
  - `PATCH /api/features/<id>/dependencies/<dependency id>` takes `kind` and `note` by presence (an empty or null note clears it) and answers 200 with the row; `DELETE` answers 204. Both reach a dependency through either of its two features.
  - `GET /api/products/<id>/feature-dependencies` answers the paginated envelope `{data, total, page, perPage}`; each row carries the edge fields plus `dependent` and `prerequisite` feature views.
  - An error body is `{code, message}`; the cycle refusal adds `path`, an array of `{id, ref, slug, title}` from the prerequisite to the dependent, and its message already reads `this dependency would close a cycle of requires dependencies: A requires B requires A`.
  - The feature id in the path and `dependsOnFeatureId` are UUIDs. The note is plain text of at most 2000 characters; the web app renders it without Markdown.
- `internal/cmd/subfeatures.go` is the pattern: `[feature-id]` positional or `--feature`, `tabwriter` tables, `--json` through `printJSON`, free text through `withValueFiles`.
- `resolveFeatureRef` in `internal/cmd/work.go` resolves a `KEY-N` reference through `GET /api/features/resolve?ref=` and passes a UUID through; `canonicalFeatureKey`, `uuidFlagPattern` and `tableRow` live in `internal/cmd/workhelpers.go`.
- `Factory.listAll` (`internal/cmd/paginate.go`) reads every page of an envelope list and merges it; `writeWarning` (`internal/cmd/erroroutput.go`) writes a sanitized `warning:` line; `apiError` (`internal/cmd/factory.go`) ends an API refusal with `(status N, code c)` and keeps the raw body, which `wikiPageExistsError` (`internal/cmd/wiki.go`) shows how to read for a rewritten message.
- Pinned tables a new command must enter: `paginatedListCommands` (`internal/cmd/paginate_test.go`), `valueFileFlags` and the request-body cases (`internal/cmd/valuefile_test.go`), `freeTextFlagNames` (`internal/cmd/flag_format_test.go`), `commandsWithoutResponseData` and the doc checks (`internal/cmd/skill_docs_test.go`), the leaf-argument walk (`internal/cmd/root_test.go`) and the golden `docs/commands.json` (`internal/tools/cmdtree`).
- Docs: the group tables in `README.md` and `skills/zensu/reference.md`, the command map and ground rules 2, 8 and 10 in `skills/zensu/SKILL.md`, the lists of paginated commands and of commands without `--json` in all three.

Delivery after the review chain: one `feat(dependencies):` commit, the branch pushed and a pull request against `main` that names ZEN-340; no tag, no merge, no release.

**Approach**: Vanilla implementation (strict TDD discipline not in effect for this chain) | **Tech Stack**: Go 1.25.5 (go.mod; local toolchain go1.26.3), cobra/pflag, stdlib `testing` | **Coverage**: `go test -coverprofile=<scratch>/cover.out ./internal/cmd/ && go tool cover -func=<scratch>/cover.out` (changed files) @ 90% lines (default-90%)

## Requirements
| ID | Requirement | Source |
|----|-------------|--------|
| AC-001 | `zensu dependencies list <feature>` (and `zensu deps list <feature>`) prints one table with a header and one row per dependency of both directions: the direction (`depends on`, `required by`), the kind, the other feature's reference, title and status, `yes` or `no` for blocking, the source, the dependency id and the note | spec |
| AC-002 | When the server's answer carries `truncated: true`, the table is followed by exactly one `warning:` line on stderr that says dependencies are missing and names `dependencies list --product`; with `--json` stdout holds the server's response unchanged, `truncated` included, and stderr stays empty | spec |
| AC-003 | `zensu dependencies list --product <product-id>` reads every page: 245 dependencies served in 100-row pages arrive as 245 table rows, and with `--json` as one envelope `{data, total, page, perPage}` holding 245 rows | spec |
| AC-004 | `zensu dependencies add ZEN-12 --on ZEN-7 --kind uses --note-file <path>` resolves both `KEY-N` references, sends `POST /api/features/<id of ZEN-12>/dependencies` with `dependsOnFeatureId` (the id of ZEN-7), `kind` and the file's text as `note`, and prints one line that names the new dependency's id; without `--kind` and `--note` the body carries only `dependsOnFeatureId` | spec |
| AC-005 | `zensu dependencies update <feature> <dependency-id> --kind requires` sends `PATCH /api/features/<id>/dependencies/<dependency-id>` with exactly `{"kind":"requires"}`; `--note ""` sends `{"note":""}`; without `--kind`, `--note` and `--note-file` the command fails before any request | spec |
| AC-006 | `zensu dependencies remove <feature> <dependency-id>` sends `DELETE /api/features/<id>/dependencies/<dependency-id>` and, after the server's 204, prints one confirmation line that names the dependency id | spec |
| AC-007 | A server refusal exits 1 and ends the `error:` line with its status and code (`dependency_exists`, `dependency_limit_reached`, `dependency_prerequisite_not_found`, `dependency_self`); with `--json` the last stderr line is the JSON error object carrying that code; a `dependency_cycle` refusal names the cycle as `A requires B requires A`, built from the response's `path` | spec |
| AC-008 | (deprecated) `go test ./internal/cmd/ ./internal/tools/cmdtree/`, `go vet ./...` and `GOOS=windows go vet ./...` pass, and `gofmt -l` lists none of the touched Go files. Dropped as an acceptance criterion before any verification: the full-suite and lint evidence runs measure exactly these commands, and a live check may not cite them, so it would only run them a second time. FR-010 keeps the requirement | spec |
| FR-001 | The root command registers the group `dependencies` with the alias `deps` and the subcommands `list`, `add`, `update` and `remove`; every leaf declares its positional arguments | spec |
| FR-002 | A feature (positional `[feature]`, `--feature`, `--on`) is accepted as a UUID or as a `KEY-N` reference, which is resolved through `GET /api/features/resolve?ref=`; any other value fails before a request. A dependency id and `--product` must be UUIDs | derived |
| FR-003 | `list` takes exactly one of a feature and `--product` and names the missing or the conflicting input otherwise | spec |
| FR-004 | `add` and `update` take the note inline (`--note`, labelled plain text) or from a file or stdin (`--note-file`) through the shared value-file helper | spec |
| FR-005 | `list`, `add` and `update` accept `--json` and print the server's response (the merged envelope for `list --product`); `remove` returns no data, has no `--json` and is listed among the commands without response data | spec |
| FR-006 | Every server string a table or a confirmation line prints passes the terminal sanitizer, and a note with line breaks prints on one line | derived |
| FR-007 | The cycle refusal is rebuilt from the structured `path` of the response and keeps status and code; a cycle response without a usable `path` and every other refusal keep the server's message | spec |
| FR-008 | Tests on the fake API cover every command with its request, its output and its refusals, the truncated list and the paginated product list; the pinned tables for paginated lists, value files, free-text formats and commands without response data name the new commands | spec |
| FR-009 | `skills/zensu/reference.md`, `skills/zensu/SKILL.md` and `README.md` describe the group in plain words, without server file paths or type names, and `docs/commands.json` matches the command tree | spec |
| FR-010 | The tests of `internal/cmd` and `internal/tools/cmdtree`, `go vet ./...` and `GOOS=windows go vet ./...` pass, and `gofmt -l` lists none of the touched Go files; the full-suite and lint evidence runs measure this | derived (replaces AC-008) |

## Preconditions
| Name | Type | Verification | Status | Decision |
|------|------|--------------|--------|----------|
| go | CLI | `command -v go` (go1.26.3) | present | — |
| gofmt | CLI | `command -v gofmt` | present | — |
| git | CLI | `command -v git` | present | — |
| gh (authenticated) | CLI | `gh auth status` | present | — |
| python3 (loopback fake API for the live CLI check) | CLI | `python3 --version` (3.14.3) | present | — |
| docs/commands.json | fixture | `[ -f docs/commands.json ]` | present | — |
| skills/zensu/reference.md | fixture | `[ -f skills/zensu/reference.md ]` | present | — |
| skills/zensu/SKILL.md | fixture | `[ -f skills/zensu/SKILL.md ]` | present | — |
| README.md | fixture | `[ -f README.md ]` | present | — |
| cli acceptance driver | driver | `go build -o <scratch>/deps-baseline/zensu ./cmd/zensu` on `0181194`, run against a loopback fake API with an isolated `ZENSU_CONFIG_DIR` | present | — |

## Cross-Layer Value Flow Pairings
(Per Principle 2 — Cross-Layer Value Flow Pairing. Omit table body if no pairings; keep the heading so Phase 6 audit can detect absence vs zero rows.)

| Feature Step | New Value | Unchanged Layer (file / module) | Characterization Step | Seam Asserted |
|--------------|-----------|---------------------------------|------------------------|----------------|

## Status Legend
| [ ] Not started | [R] RED test | [I] Implemented | [G] GREEN | [RF] Refactored | [!] Blocked | [W] Wired |

## Steps
| Step | Type | Description | Test File | Depends On | Status | Attempts | Covers |
|------|------|-------------|-----------|------------|--------|----------|--------|
| S1 | Feature | Group, feature references and `list` | internal/cmd/dependencies_test.go | — | [I] | 1 | FR-001, FR-002, FR-003, FR-005, FR-006, AC-001, AC-002, AC-003 |
| S2 | Feature | `add`, `update`, `remove` and the cycle refusal | internal/cmd/dependencies_test.go | S1 | [I] | 1 | FR-002, FR-004, FR-005, FR-006, FR-007, AC-004, AC-005, AC-006, AC-007 |
| S3 | Feature | Fake-API tests and pinned tables | internal/cmd/dependencies_test.go | S2 | [I] | 1 | FR-008, AC-001, AC-002, AC-003, AC-004, AC-005, AC-006, AC-007 |
| S4 | Feature | Skill docs, README and command contract | internal/cmd/skill_docs_test.go | S3 | [I] | 1 | FR-009, FR-010 |
| S5 | Integration | Contract, vet and format checks (verified, no change expected) | internal/tools/cmdtree/main_test.go | S4 | [W] | 1 | FR-010 |

### Step S1 — Group, feature references and `list`
- **Covers**: FR-001, FR-002, FR-003, FR-005, FR-006, AC-001, AC-002, AC-003
- **Files**: `internal/cmd/dependencies.go` (new: the group, the feature-reference and id checks, `list` in its feature and product forms, the table and the truncation warning), `internal/cmd/root.go` (registers the group)

### Step S2 — `add`, `update`, `remove` and the cycle refusal
- **Covers**: FR-002, FR-004, FR-005, FR-006, FR-007, AC-004, AC-005, AC-006, AC-007
- **Files**: `internal/cmd/dependencies.go` (the three writing commands, their confirmation lines, the cycle message built from `path`)

### Step S3 — Fake-API tests and pinned tables
- **Covers**: FR-008, AC-001 to AC-007
- **Test**: `internal/cmd/dependencies_test.go` on `newFakeAPI`, asserting requests, exact output lines, both streams and the refusals; entries for the new commands in `internal/cmd/paginate_test.go`, `internal/cmd/valuefile_test.go`, `internal/cmd/flag_format_test.go` and `internal/cmd/skill_docs_test.go`

### Step S4 — Skill docs, README and command contract
- **Covers**: FR-009, FR-010
- **Files**: `skills/zensu/reference.md`, `skills/zensu/SKILL.md`, `README.md`, `docs/commands.json` (regenerated with `go run ./internal/tools/cmdtree`)

### Step S5 — Contract, vet and format checks
- **Covers**: FR-010
- **Files**: none expected; the doc tests, the golden test of `internal/tools/cmdtree`, both `go vet` runs and `gofmt -l` are read on the finished tree

**Checkpoint**: `go test ./internal/cmd/ ./internal/tools/cmdtree/` + `go vet ./... && GOOS=windows go vet ./...` + `gofmt -l` over the touched Go files pass (the full suite runs in the Phase 6 audit, not here — unless the Phase 5 fallback fires)

## Final Verification
- All test suites pass, and the full suite is recorded green on the final tree by the evidence runner (`--evidence-run --scope full`)
- Coverage report generated for changed files (threshold: 90% lines, default-90%)
- Every active `AC-###` criterion verified live on the final tree (`/zensu:verify-feature --chain`, one `--acceptance-record` per criterion); a dropped criterion keeps its row, marked `(deprecated) <text>`
