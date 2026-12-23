# Changelog

All notable changes to deadend-ledger are recorded here. Versions follow
semantic versioning.

## v0.3.0 — 2026-12-24

Hardening release for the record and inject paths, plus the fixture evidence and
demo record that prove the core promise.

### Fixes

- **The fixture test really fails and the demo excerpt is real output.**
  `TestTokenRefresh` now asserts the refresh loop invariant and fails on the
  broken client-side path; `examples/fixture-demo.sh` runs the recorded evidence
  locator and captures its actual output instead of a hand-written excerpt.
  `docs/demo-results.json` and `demo/fixture/before_after.md` were re-recorded
  from that run with the accurate failing location.
- **Past-due expiries are rejected before writing.** `deadend record` refuses an
  `expires_at` earlier than today or earlier than `observed_at` in both flag and
  prompt paths, writes nothing, and only promises injection when the tombstone
  is live. Existing ledgers with past-due records still load, show and review.
- **Commands and hooks resolve the repository root.** `init`, `record`, `show`,
  `inject`, `review` and `revive` (plus the scope suggestion) walk up to the
  nearest `.git` or `.deadend/ledger.jsonl`, so recording from a subdirectory
  appends to the one repo ledger instead of creating a detached one. Directories
  with neither marker keep using the current directory.
- **Oversized records are rejected before append.** `Tombstone.Validate` bounds
  `evidence.locator` to 1024 bytes, `scope` to 64 entries of 512 bytes each,
  `revive_when` to 512 bytes, and the marshaled record line to 65536 bytes, so an
  accepted record can never break later ledger loads.
- **Unicode scope keys tokenize and match.** The matcher keeps Unicode letters
  and digits, so scopes such as `刷新逻辑.go` match prompts quoting the path.
- **Inject reports an unreadable ledger without failing the hook.** A permission
  error or `ENOTDIR` ledger now produces a stderr warning naming the ledger path
  and still exits 0; a missing ledger stays silent and strict `show`/`record`
  still fail.
- **Transcript reading survives oversized lines.** A line over the 4 MiB budget
  is skipped with a stderr warning and later user messages still inject; missing
  or unreadable transcript paths are reported while the hook exits 0.
- **Real TTY detection and EOF-safe prompts.** `/dev/null` is no longer treated
  as an interactive terminal, and prompt reads that hit EOF return an error
  instead of looping, so `deadend record < /dev/null` fails fast.
- **`deadend init` previews before writing and preserves settings.** The hook
  diff is printed before `.claude/settings.json` is touched, writes happen after
  explicit confirmation on a TTY (or `--yes`/non-TTY scripted input), and
  existing settings round-trip through `json.Decoder.UseNumber` so large
  integers and unknown fields are preserved exactly. A literal `null` settings
  file is refused instead of panicking.

### Polish

- **Tombstone ids are validated as 8 hex characters**, matching the schema
  error, so a hand-edited id that is not a short hash is rejected on append and
  load.
- **The injection cap counts the closing tag.** The 2400-rune block budget now
  reserves the closing `</deadend-ledger>` line and the omitted-count note
  (sized for the widest case), so a block at the boundary never exceeds the
  hard cap.
- **The demo script and recording tape run `deadend init --yes`.** The
  documented reproducers no longer block on init's hook confirmation prompt on
  a terminal, so `examples/fixture-demo.sh` leaves the hooks installed and
  re-rendering `docs/demo.tape` follows the recorded steps. `assets/demo.gif`
  was re-rendered from the updated tape, and `docs/demo-results.json` records
  the refreshed script hash.
- **Mixed CJK and camelCase scope keys split on case boundaries**, so
  `刷新Logic.go` tokenizes as `刷新` + `logic` like its ASCII counterparts.
- **CLI messages print `.deadend/ledger.jsonl` with forward slashes on every
  platform.**
- **The README quickstart is self-contained**: it captures the failing
  `go test` output to `test-output.txt` before `record --file`, and its
  `review`/`revive` example shows the output from those exact steps. The demo
  transcript notes the abbreviated capture path and the machine-dependent
  `go test` timing.

### Docs and site

- README pair, `docs/demo-results.json`, live demo transcript and site content
  refreshed to 0.3.0, including the record size limits and past-due expiry rule.

## v0.2.0 — 2026-11-19

The review/revive lifecycle announced for v0.1 is implemented, and three
ledger-safety defects found in the shipped v0.1 code are fixed.

### Fixes

- **Append is safe on a hand-edited ledger.** Recording onto a file whose last
  line had lost its trailing newline used to concatenate both JSON objects into
  one unparseable line, losing both records. Append now writes the separator
  when it is missing.
- **The scope suggestion is usable as a matching key.** `deadend record` reads
  `git status --porcelain -z`, so a non-ASCII filename is no longer recorded as
  git's octal-quoted escape, and the `.deadend/` and `.claude/` directories that
  `init` creates are never offered as scope.
- **Injection survives a corrupt ledger line.** `deadend inject` skips records
  it cannot parse or validate, reports them on stderr, and still renders the
  readable tombstones. One damaged line no longer turns the session hook into an
  error that disables every tombstone.

### Added

- **`deadend review`** lists every tombstone with its status, age in days,
  whether it injects today, and its evidence.
- **`deadend revive <id>`** appends a status-transition record once a revive
  condition holds (`--revive-when`, or the condition stored on the tombstone).
  Status changes stay append-only: the ledger keeps the original record, and
  reads resolve the last record per id while the ordinal stays at the id's first
  appearance.
- **Re-recording a revived failure re-arms it.** If the same approach and
  locator fail again after a revive, `deadend record` appends an active record
  for the same tombstone instead of refusing it as a duplicate.
- **Command-layer end-to-end tests** cover the record → inject → review →
  revive → re-arm lifecycle.

### Docs and site

- The bilingual README now documents the shipped lifecycle; the roadmap and
  limitations no longer describe review/revive as planned.
- Product site content version refreshed to 0.2.0.

## v0.1.0

Initial release: tombstone schema and validation, append-only JSONL ledger,
deterministic scope matching, fixed-template injection with a hard context cap,
and the Claude Code hook installer.
