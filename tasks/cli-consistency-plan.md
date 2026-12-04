# CLI consistency plan

Status: implemented in the working tree on 2026-12-04. The CLI now uses the
subcommands in this plan. The per-PR breakdown below is retained as the design
record.

## What changes

One command per work mode, one `--provider` flag, and shared request and proxy flag groups. Disabled and deprecated flags are removed. The request path does not change.

## PR sequence

Landing order is CLI-1 through CLI-5. Every PR branches from trunk and waits for the PR before it because all of them edit `main.go`. CLI-5 can draft after CLI-2 and lands last.

```mermaid
flowchart LR
  trunk --> cli1[CLI-1 flag builders]
  cli1 --> cli2[CLI-2 subcommands]
  cli2 --> cli3[CLI-3 remove legacy flags]
  cli3 --> cli4[CLI-4 remove root modes]
  cli4 --> cli5[CLI-5 docs]
```

## Decisions to confirm

1. **Compatibility window.** Recommended: one release where the old root flags still work as hidden aliases and print a one-line migration hint, then delete them. The clean-break variant folds CLI-2's alias layer into CLI-4.
2. **Provider rule.** Recommended: `--provider` is required for `discover` and `bench`, because both contact exactly one provider. `update` contacts every provider and takes no `--provider`.
3. **Command names.** Recommended: `discover words`, `discover brute`, `update`, `bench words`, `bench brute`, `dashboard`, `proxy refresh`, `proxy filter`.
4. **Direct routing.** Recommended: absence of `--proxies` means direct. Delete the `off` value.
5. **`--cooldown`.** Recommended: keep it as a request control and remove its deprecation marker.

## Target grammar

```text
crawler discover words FILE --provider NAME [request flags] [proxy flags]
crawler discover brute --provider NAME [--min N] [--max N] [--resume] [request flags] [proxy flags]
crawler update [request flags] [proxy flags]
crawler bench words FILE --provider NAME [request flags] [proxy flags]
crawler bench brute --provider NAME [--min N] [--max N] [request flags] [proxy flags]
crawler dashboard [--addr ADDRESS]
crawler proxy refresh [-o FILE] [--source URL] [--limit N] [--timeout DURATION]
crawler proxy filter LIST [-o FILE] [--failures FILE] [--rounds N] [--all-rounds] [--concurrency N] [--timeout DURATION] [--unique-hosts]
```

Shared flag groups:

- Request flags: `--workers`, `--rps`, `--timeout`, `--cooldown`.
- Proxy flags: `--proxies`, `--proxy-reuse-min`, `--proxy-failures`, `--proxy-save`.
- Brute flags: `--min`, `--max`, `--resume`.

## Migration table

| Old invocation | New invocation |
|---|---|
| `crawler --greenhouse --words FILE` | `crawler discover words FILE --provider greenhouse` |
| `crawler --lever --brute --min 1 --max 2` | `crawler discover brute --provider lever --min 1 --max 2` |
| `crawler --update --jobs` | `crawler update` |
| `crawler --dashboard --addr 127.0.0.1:9090` | `crawler dashboard --addr 127.0.0.1:9090` |
| `crawler --greenhouse --words FILE --bench` | `crawler bench words FILE --provider greenhouse` |
| `crawler --proxies off --words FILE --greenhouse` | `crawler discover words FILE --provider greenhouse` |
| `crawler --browse` | `crawler dashboard` |
| `crawler proxy refresh` | unchanged |
| `crawler proxy filter LIST` | unchanged |

## CLI-1: Add shared flag builders

- [ ] Depends on: nothing. Branch from trunk.
- [ ] Files: `main.go` or a new `cli_flags.go`, and `cli_test.go`.
- [ ] Add `addProviderFlag`, `addRequestFlags`, `addProxyFlags`, and `addBruteFlags` that bind to the existing `cliOptions`.
- [ ] Keep one options struct. Do not split it yet. The split is only worth it if per-command ownership becomes unclear.
- [ ] Keep the current root command wired to the same structs. No behavior change.
- [ ] Result: identical flags, defaults, validation, and help text.

Verification:

- [ ] Unit: existing `cli_test.go` passes unchanged.
- [ ] Live: `go run . --help` output matches the saved baseline byte for byte.
- [ ] Perf: `Measure-Command { go run . --help }` stays within 2x of the trunk baseline.

## CLI-2: Add the subcommand surface and `--provider`

- [ ] Depends on: CLI-1.
- [ ] Files: `main.go`, new `cli_commands.go`, `cli_test.go`.
- [ ] Add `discover words`, `discover brute`, `update`, `bench words`, `bench brute`, and `dashboard`.
- [ ] Add `--provider NAME` and validate it against `registeredProviders()`. Reject unknown providers before any request.
- [ ] Map each command to the existing `runWork`, `updateAllJobs`, and dashboard entry points.
- [ ] Keep the old root flags working as hidden aliases that print one migration line, for example `use "crawler update"`.
- [ ] Result: both surfaces work and dispatch to the same code.

Verification:

- [ ] Unit: table tests for every new command, a missing provider, an unknown provider, and a conflicting proxy flag.
- [ ] Live: `go run . bench brute --provider greenhouse --min 1 --max 1` completes one request and exits 0.
- [ ] Live: `go run . --update --jobs` prints the migration hint and still dispatches.
- [ ] Perf: the bench run's wall time stays within 10% of the CLI-1 baseline.

## CLI-3: Remove true legacy flags

- [ ] Depends on: CLI-2.
- [ ] Files: `main.go`, `cli_test.go`, `README.md`, `DESIGN.md`, `specs/job-dashboard/SPEC.md`.
- [ ] Delete `--browse`, `--collect-proxies`, `--proxy-sources`, `--collect-iterations`, `--collect-unique-hosts`, `--allow-direct-fallback`, and `--proxy-probe-timeout`.
- [ ] Remove their validation branches and the legacy help group.
- [ ] Remove the `--browse` compatibility criterion from `specs/job-dashboard/SPEC.md`.
- [ ] Move `--cooldown` into request controls and remove its deprecation marker.
- [ ] Result: help has no legacy section, and removed flags fail as unknown.

Verification:

- [ ] Unit: one table case per removed flag asserting a non-zero exit and an `unknown flag` error.
- [ ] Live: `go run . --collect-proxies x` exits 1 and does not contact a provider.
- [ ] Live: `go run . --help` has no `Legacy and disabled options` group.
- [ ] Perf: help latency stays within 2x of the CLI-1 baseline.

## CLI-4: Remove the old root interface

- [ ] Depends on: CLI-3.
- [ ] Files: `main.go`, `cli_test.go`, `README.md`, `DESIGN.md`, `specs/checkpoint-recovery/SPEC.md`.
- [ ] Delete the root `--words`, `--brute`, `--update`, `--jobs`, `--dashboard`, `--bench`, `--resume`, `--min`, `--max`, `--addr`, and the five provider booleans.
- [ ] Delete the `off` value for `--proxies`. Absence means direct.
- [ ] Replace the `--update --jobs` invocation rule in `specs/checkpoint-recovery/SPEC.md` with `crawler update`.
- [ ] Make the root command print help and exit 0 when it receives no subcommand.
- [ ] Result: one grammar, with per-command flags only.

Verification:

- [ ] Unit: every removed flag is rejected, every new command parses, and `--proxies` absent selects direct.
- [ ] Live: each new command's `--help` lists only its own flags.
- [ ] Live: `go run . discover words FILE --provider greenhouse --proxies proxies.json` runs end to end on a small file.
- [ ] Live: `go run . --words FILE` exits non-zero and names `discover words`.
- [ ] Perf: the bench run stays within 10% of the CLI-2 baseline.

## CLI-5: Documentation and migration table

- [ ] Depends on: CLI-4.
- [ ] Files: `README.md`, `DESIGN.md`, `GLOSSARY.md` if it names CLI terms.
- [ ] Rewrite the usage sections around the new grammar and remove the legacy flag table rows.
- [ ] Add the migration table above and one worked example per command.
- [ ] Update the `DESIGN.md` CLI section, which currently says the root remains the discovery command.
- [ ] Result: the docs match the binary.

Verification:

- [ ] Unit: no code. The PR touches docs only.
- [ ] Live: run every command in the README examples and confirm exit codes.
- [ ] Perf: not applicable, no runtime path.

## Out of scope

- Changing discovery, job-update, proxy, or dashboard behavior.
- Adding shell completions beyond what Cobra already generates.
- A config file or environment-variable rewrite.
- Renaming the `crawler` binary.

## Unproven

- Live ATS responses under the new command names.
- Operator muscle memory and external scripts outside this repo.
- macOS and Linux parity for the `Measure-Command` checks, which are PowerShell only.
- Shell completion behavior after the flag removals.