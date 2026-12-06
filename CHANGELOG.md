# Changelog

The first release is v0.1.0 (its heading carries no date until the tag is cut).
Each hand-cut tag gets one heading.
Entries are written for someone deciding whether to bump: what changed for
them, and for anything breaking, what to do.

## v0.13.0

- `pkg/urngolden`: `Declared` (and `DeclaredWith`) runs a Pulumi program under
  mocks and returns, as sorted deterministic JSON, everything it declared:
  every resource's URN, type, name, parent, provider reference, aliases,
  `retainOnDelete`, `protect`, `dependsOn`, `ignoreChanges`,
  `deleteBeforeReplace`, import id and inputs, plus every invoke. `Compare`
  holds it to a golden file (`UPDATE_GOLDEN=1` rewrites; a difference names
  each URN ADDED, REMOVED or CHANGED). `CompareFrozen` holds a chosen subset
  (a tunnel, its secret, its token parameter) to a file that only
  `UPDATE_FROZEN=1` rewrites and otherwise fails with a message starting
  "STOP: owner go". `ConfigFromStackFile` reads a checked-in
  `Pulumi.<stack>.yaml` as the program's config, replacing `secure:` values by
  a placeholder.
- `pkg/urngolden`: a golden holds no secret. A value marked secret, an input
  whose key matches `token|secret|password|key` (other than `*Id`, `*ID`,
  `*Name`), what the mock generates for a random resource or a private key,
  and any string that holds one of those, is recorded as `[secret]`.
  `AssertNoSecrets` (run on every golden `Compare`, `CompareFrozen` and the
  writers handle) fails on PEM blocks, JWTs, Cloudflare token shapes, AWS
  access keys and long base64 or hex blobs, and reports the kind and line,
  never the value.

## v0.12.1

- Dependency updates.

## v0.12.0

- `pkg/pipeline`: the checkout gate accepts a detached HEAD that is exactly
  the tip of origin's default branch. It fetches `origin`, asks the remote
  which branch is its default and where it points (`git ls-remote --symref
  origin HEAD`) and compares; a fresh worktree at the fetched tip now deploys
  without `git switch master && git merge --ff-only origin/master`. A
  detached HEAD behind, ahead of or diverged from that tip is refused, and
  the message says which. `CheckCheckout` follows. Under `CI=true` nothing is
  skipped (or logged) for a detached HEAD at the tip, and a detached HEAD
  elsewhere is skipped and logged as before.
- `pkg/pipeline`: **behaviour change for repositories that declare
  `Ownership.Stacks` (`owned_stacks:`).** `deploy` and `destroy` now refuse a
  branch that is ahead of its upstream (unpublished commits), alongside the
  existing refusal of one that is behind. Push (and merge) first, or pass
  `--allow-stale-checkout`. Repositories that declare nothing keep allowing
  a branch ahead of its upstream. The refusal's hint now names the way out.

## v0.11.0

- `pkg/pipeline`: external inputs. A repository declares the files its
  deploy reads that are published elsewhere (`ExternalInput`, through
  `Config.Inputs` or `MultiConfig.Inputs`), each with a `Source` reference, a
  required `MaxAge` and optional `Stacks`. `deploy` hashes the local copy,
  asks the `InputResolver` registered for the source's scheme
  (`Config.InputResolvers`) for the published digest and time, and refuses
  when the digest differs, when the publication is older than `MaxAge`, when
  the lookup fails or when the scheme has no resolver; the copy is hashed
  again before every step. `diff` warns and `diff --expect-no-changes`
  refuses; `destroy` and `refresh` are not gated. The source is never
  printed. `RunOptions.AllowStaleInputs` waives the age check only. The
  library does no fetching. Additive: with nothing declared, nothing changes.
- `pkg/pulumicli`: `.pulumi-pipeline.yaml` accepts an `inputs:` list
  (`name`, `path`, `source`, `max_age`, `stacks`), which becomes
  `pipeline.ExternalInput`. An `inputs:` key with no entries is refused
  rather than read as "not declared", and a malformed entry is refused for
  every command. `Options.InputResolvers` supplies a resolver per source
  scheme; the built-in `file:` scheme (`FileInputResolver`) reads a JSON
  descriptor from disk and is meant for tests and fixtures. `deploy` takes
  `--allow-stale-inputs`, which waives `max_age` only. `pipeline.MultiConfig`
  hands `Inputs` and `InputResolvers` to every scope. Additive.

## v0.10.1

- `github.com/klauspost/compress` v1.20.3, which fixes GO-2026-6865 (a panic decoding two-block frames).

## v0.10.0

- `pkg/pipeline`: two opt-in refusals for `deploy` and `destroy`, declared
  by a repository through `Ownership` (`MultiConfig.Ownership` or
  `Config.Ownership`). `Origin` (`owner/name`) refuses a checkout whose
  remote is a clone of another repository (`CheckOrigin`); `Stacks`
  (`scope/stack` patterns) refuses a stack the repository does not own.
  Neither is covered by `--allow-stale-checkout` or relaxed by `CI=true`.
  `Config.Scope` is new and is set by `BuildPipelineCommands`. Additive:
  with nothing declared, nothing changes.
- `pkg/pulumicli`: `.pulumi-pipeline.yaml` accepts `origin:` and
  `owned_stacks:`, which become that declaration. An `owned_stacks:` key
  with no entries is refused rather than read as "not declared". The file
  is now read on every run, also when `--scopes-dir` or the environment
  names the scopes directory, so a malformed file is an error where before
  it was ignored; an empty file is no longer an error.

## v0.9.0

- `pkg/urngolden`: `Stacks`, the check of a scope's stacks: each stack's
  dispatch pinned to `<Dir>/urns-<stack>.yaml` (`Project`, `Names`, `Target`,
  `Dir`, `Extra`, and `Run` to swap the runner). `AWSState` and `AWSCall` are
  the mock answers an AWS program reads back (cluster endpoint and identity,
  key, role, table and bucket ARNs, the VPC IPv6 prefix, organization, SSO
  instance, subnets, AMI, policy document); `Stacks` uses them by default and
  they wrap into your own hooks. Additive.

## v0.8.0

- **Breaking: `pkg/pipeline` drops the `ActionPreview`, `ActionUp` and
  `ActionRefresh` aliases.** Use `ActionDryRun`, `ActionExecute` and
  `ActionSync`, which they equalled. No caller in the truvity, trust-form or
  finttech organisations uses the old names.

## v0.7.0

- `pkg/genfiles`: `Store`, the generated-file tree as a process sees it: an
  embedded copy behind an in-memory overlay that every write refreshes, so a
  later read in the same process sees fresh data. `NewStore`, `FS`, `Write`
  (always stamped, atomic, a no-op on identical content), `WriteYAML`,
  `WriteYAMLBy`, `Delete`, `Exists`, `Generation`, the disk-root setters, and
  the typed `Load`, `LoadFrom`, `Save` and `SaveFromMap`. Additive.
- `pkg/yamldoc` (new): the reflection-based commented-YAML encoder for
  generated values files. A `Doc` is a sequence of commented sections, each a
  struct or map; `yaml` and `style` (`quoted`, `quotekeys`, `literal`) tags,
  `KeyCommenter` and `ItemCommenter` for comments above keys and items,
  `Noder` for a type that builds its own node, `Passthrough` and `Keyed`.
  Output is deterministic (maps in sorted key order). Additive.

## v0.6.0

- `pkg/genfiles` (new): the write side of a repository's generated files.
  `Diff` and `Apply` reconcile a desired file set against disk and remove the
  stale files an `Owner` owns; `Write`, `Remove`, `EnsureStamp`, `Stamp` and the
  typed `Parse`, `Marshal` and `Canonical` persist one generated config file
  with its provenance stamp. All writes are atomic and skip identical content.
  Additive.
- `pkg/gitutils`: `GitRoot` now drops every `GIT_*` variable a git hook
  exports (not only `GIT_DIR`), keeping `GIT_CEILING_DIRECTORIES`; before, a
  hook that set `GIT_WORK_TREE` or `GIT_INDEX_FILE` could still misplace the
  root. `RootResolver` caches the root for a process that asks often. Callers
  that relied on another `GIT_*` variable steering `GitRoot` must pass the
  directory instead.

## v0.5.0

- `pkg/urngolden`: `Layout`, the check of a stack restructure: every target
  stack's registrations pinned to a golden, the target stacks held to register
  exactly what the legacy stacks they replace did (a pure re-partition: nothing
  created, nothing deleted), and the `pulumi state move` list generated from
  the same runs. `Layout.Note`, `Layout.Extra` and `Layout.State` carry the
  header note and the mock hooks. `URNsOf` returns a golden's URNs. Additive.

## v0.4.0

- `pkg/gensync`: `Hooks.PathOf` and `SyncOptions.PathOf` re-point a stack to
  the gen file that holds its outputs (or to none), for a consumer whose
  file keeps a legacy name; `WriteAt` is `Write` with that mapping. Nil keeps
  the v0.3.0 behaviour. Additive.

## v0.3.0

- `pkg/gitutils`: small git helpers (repository root with the `GIT_DIR`
  hook trap handled, branch, tag, commit, dirty checks) with a typed
  `ErrNotInRepo`. Additive.
- `pkg/yamlutils`: deterministic YAML with sorted keys and atomic file writes,
  moved out of the consuming estate. Additive.
- `pkg/urngolden`: pin the Pulumi resource names (URNs), parents, options
  and aliases a program registers under Pulumi mocks, with an
  `UPDATE_GOLDEN=1` rewrite and a diff that names every added, removed and
  changed resource. Also `RunProps`/`AssertProps`, `RunMoves`/`LegacyURNs`
  for alias checks, hooks (`Recorder.Extra`, `Recorder.State`) for the reads and
  created-resource outputs a program needs answered, and `FakeAWS` (an offline AWS endpoint that answers
  "nothing exists yet"). The Pulumi project name is a parameter of every
  run. Additive.
- `pkg/gensync`: write a deployed stack's non-secret outputs into a committed
  `gen/{scope}/{stack}.yaml` under the consumer's config directory. `Hooks`
  plugs into `pulumicli.Options` (a stack is synced only once its file
  exists); `Sync` reads outputs back with `pulumi stack output` for a stack
  deployed earlier. The consumer supplies the `Saver` that owns the file's
  shape and header. Additive.

## v0.2.0

- Gate: under `CI=true` the checkout gate skips the upstream comparison
  (a runner's detached HEAD has none) instead of refusing, logging each
  skipped check at WARN. A dirty tree, a non-git directory and a branch
  that has an upstream are refused or compared exactly as before, and
  `--allow-stale-checkout` still overrides everything. Nothing to do on a
  runner that exports `CI=true`, which now deploys from a detached HEAD
  without the flag; if you had scripted the flag in CI, you can drop it.
  Caveat: a local shell that exports `CI=true` bypasses the same checks.
  See `docs/decisions/0003-ci-relaxes-the-checkout-gate.md`.

## v0.1.0

- The pipeline engine (`pkg/pipeline`): steps with per-action support, a DAG
  with topological order and transitive dependency and dependent resolution,
  typed steps whose outputs feed later steps, a graph view, and the
  `list`, `graph`, `diff`, `deploy`, `refresh`, `destroy` and `doctor`
  commands per scope.
- The Pulumi step (`pkg/pulumistep`): the Automation API as a step, the
  provider-version-only diff filter, a health check that finds stack locks
  and pending operations, and scope discovery from a directory of programs.
- `pkg/pulumicli` and the `pulumi-pipeline` command: scopes come from
  `--scopes-dir`, `PULUMI_PIPELINE_SCOPES_DIR` or `.pulumi-pipeline.yaml`,
  never from a built-in path; `OutputHooks` is where a caller persists
  stack outputs.
- Gate: `deploy` and `destroy` refuse a dirty checkout or one behind its
  upstream (after fetching it), or one that cannot be verified;
  `--allow-stale-checkout` overrides and warns.
- Gate: every successful apply is followed by a refresh-preview, and the
  step fails if that preview plans any delete or replace.
- Gate: `diff --expect-no-changes` fails any step whose preview reports a
  change.
- Gate: every step runs under `--step-timeout` (30 minutes by default; 0
  disables), and a step that ignores its cancellation is abandoned rather
  than waited on.
