# AGENTS.md

Guidance for coding agents working in the `cuttle` repository.

## Repository

- `cuttle` is a self-hosted LLM gateway written in Go with an embedded React
  admin console (Vite, Ant Design, React Flow).
- `go.mod` uses published module tags (`core`, `x`,
  `github.com/ginuerzh/llm-api-converter`) and has no local `replace`
  directives. Do not reintroduce a replace to make a local sibling change
  compile; publish a tag instead.
- Inside `/root/code/go-gost`, the parent workspace contains a `go.work`. Run Go
  commands in this repository with `GOWORK=off` so the tagged module versions
  are used instead of the local workspace directories.
- `README.md` is the user guide; `DOCKER.md` covers image builds. Keep both in
  sync with behavior changes.
- Do not add a `.memory/` directory here: this repository has an upstream
  remote. Project memory lives in `/root/code/go-gost/.memory/`.

## Commands

```bash
# Build the console, then the binary
(cd web && npm ci && npm run build)
GOWORK=off go build -o cuttle .

# Zero-config first run (no cuttle.yaml)
CUTTLE_DATA=./data ./cuttle serve

# Full Go gate
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off go test ./... -count=1

# Web gate
cd web
npm test
npx tsc --noEmit
npm run build

# Docker (from this directory; modules are fetched by tag)
docker build -t cuttle .
```

`web/` builds into `internal/admin/dist`, which is git-ignored and embedded with
`go:embed`. Rebuild the web bundle before a Go build when the console changed.

## Architecture

| Path | Responsibility |
| --- | --- |
| `main.go` | CLI: `serve`, `hash-password`, `SIGHUP` reload; first-run bootstrap wiring and session reset. The admin server starts only when `admin.passwordHash` is set. |
| `internal/bootstrap` | Zero-config path resolution, first-run config generation, admin password generation, and ignored-env warnings. |
| `internal/identity` | Entity id minting and validation (shape, prefixes, derivation). |
| `internal/config` | Strict YAML schema, environment expansion, defaults, validation, entity-id migration and atomic `0600` writes. |
| `internal/gateway/auth.go` | Data-plane gateway-key authentication, request-head replay and fixed 401 responses. |
| `internal/gateway/build.go` | Compiles one hop entry per entrypoint and inbound protocol variant, each wrapping an inner group over the entrypoint's ordered route bindings; route plans are cached by route id. |
| `internal/gateway/bindingprobe.go` | cuttle-owned command probe runner: one goroutine per probed binding, marker verdicts for every protocol variant, and the in-memory entrypoint health snapshot. |
| `internal/gateway/protocol.go` | Inbound protocol path groups and path/model matcher construction. |
| `internal/gateway/upstream.go` | Resolves default and per-protocol upstream targets per node and rewrites inbound paths/models. |
| `internal/provider` | Provider adapters, model catalogs, API classification, auth. |
| `internal/rewriter` | Body protocol conversion through `llm-api-converter`. |
| `internal/admin` | Management API, sessions, configuration mutation, embedded console. |
| `internal/stats` | SQLite request store, recorder, rollups and graph aggregation. |
| `web/` | Admin console source. |

The data plane uses the x hop group and selector. Do not replace that machinery
with a custom dispatcher unless the task explicitly requires it.

## Routing invariants

The only routing chain is:

```text
Entrypoint -> ordered route bindings -> Route -> Node -> Provider model
```

- Entrypoint matching is by specificity, then by declaration order: exact
  beats prefix beats `*`, scored by the literal byte count of the
  longest-matching glob; ties go to the entry with fewer `*`, then to the
  declaration order. Never make route order semantic across entrypoints.
- An entrypoint has an immutable id, a display name, a non-empty list of
  client-model globs and an **ordered list of route bindings**. No bindings is a
  draft: the entrypoint still claims its models (by specificity), but every
  matching request fails with a 5xx (x returns 502 for the zero-node hop) and is
  recorded as unrouted. `*` is an explicit catch-all.
- A binding is `{route, probe?, when?}` and holds a route id, never a display
  name. `when` is empty, `subagent` or `compact`; it restricts the binding to
  one traffic class. Bindings are inline config: they have no id and are never
  addressable through an API path. Duplicate route ids inside one entrypoint
  are rejected.
- Selection priority is by category, then by order: probed bindings are tried
  first in declaration order, then every probe-less binding in declaration
  order. A binding without a `probe` is legal in any position and any number of
  them may exist, but only the first probe-less binding can serve, and only when
  every probe is ineligible. The build logs one warning per probe-less binding
  after the first because it can never serve; that is a warning, not a
  validation error. `bindingOrder` in `internal/gateway/build.go` owns the order
  fed to the inner group; the per-binding entry slice stays index-aligned with
  the configuration for the probe runner.
- The probe is command-only (`sh -c`, `cmd /C` on Windows): exit 0 = eligible,
  anything else = ineligible. It runs once per binding per interval,
  independent of how many protocol variants the binding compiles to, and it
  never calls a provider API. `probe.command` is never passed through
  `config.ExpandEnv`.
- `buildHopGroup` returns the probe set unstarted; `apply` starts it right after
  the hop swap and stops the previous set there too, so a draining build never
  keeps marking a hop and two runners never drive one binding. Only the old hop
  close and the rewriter unregister stay in the 30s grace window, and a failed
  build starts nothing.
- Binding markers are written only by the probe runner. Never mark, reset or
  read node `failCodes` markers from probe code, so node `dead` badges keep
  their meaning. `GET /api/entrypoints/health` reads the same markers with
  `xs.IsFailed`, so its `eligible`/`active` rows and the inner group cannot
  disagree.
- The outer hop group selector stays FIFO with **no filters**: an entrypoint
  whose bindings are all ineligible must never fall through to a later
  entrypoint. The inner per-entrypoint group owns binding eligibility with
  `FIFO + FailFilter(1, failTimeout)`, where `failTimeout` is twice the longest
  probe interval, floored at 10s.
- When every probed binding is ineligible, the first probe-less binding serves.
  With no probe-less binding, x's last resort serves the first entry of the
  inner group, which is the first probed binding. Both are accepted behavior;
  never return a 502 for this case and do not add a cuttle dispatcher to change
  it.
- `GET /api/entrypoints/health` emits `bindings[]` in the same priority order as
  the data plane (class-conditioned bindings first, then unconditional ones,
  and inside each tier probed before probe-less, each in configuration order),
  keeps `index` as the configuration index, and sets `fallback` only when at
  least one **unconditional** binding has a probe and none of the unconditional
  probed bindings is eligible. `active` is drawn from the unconditional
  bindings only, so a conditioned binding is never active and never contributes
  to `fallback`. An entrypoint with only probe-less bindings serves the first
  one with `fallback: false`.
- Entrypoint precedence and binding choice are separate decisions. The body's
  `model` field decides entrypoint precedence and never selects a binding;
  paths never affect either, they only select the upstream wire API inside a
  matched entrypoint. There is no host matching and no client-model
  pass-through.
- Binding choice consults the tables in `internal/agent` in addition to probe
  eligibility. A binding may carry `when: subagent`: it then serves only
  requests carrying one of the marker headers (`x-claude-code-agent-id`,
  `x-parent-session-id`, `x-openai-subagent`), and every other request uses the
  bindings without `when`. A binding may carry `when: compact`: it then serves
  an agent's own conversation compaction — Codex's `x-openai-subagent: compact`,
  DSH's `x-deepseek-harness-compact`, or a known compaction prompt in the
  system prompt, last user message, or Responses input. Both classes share the
  conditioned tier and are ordered by configuration; put `compact` first when a
  subagent can compact. The rules are generated from the same tables `stats`
  uses to record the class, so the decision and the record cannot drift. Body
  matching sees x's matcher body prefix (1 MiB by default), not the whole
  request: a history larger than that can lose the tail, and a client not in the
  prompt table is not classified.
- The class tier outranks the probe tier: `bindingOrder` feeds conditioned
  bindings before unconditional ones, and `probePriorityOrder` mirrors it so the
  health payload cannot disagree with the data plane. Inside each tier the
  existing rule holds (probed before probe-less, then configuration order).
- An entrypoint with bindings must keep at least one without `when`, or lead
  traffic would have no eligible binding and x would answer 502; validation
  rejects it. A draft (zero bindings) stays valid. A conditioned binding whose
  probe is ineligible degrades to an unconditional binding; one whose route
  builds to zero nodes still 502s, exactly as a probed binding does today.
- `GET /api/subagent/health` is observation only. It cross-tabulates per-client
  traffic against marker coverage by reading `requests`; it never touches the
  hop group, the config or any marker the data plane reads, and a `regressed`
  client changes no routing decision.
- A route contains only nodes and a strategy (`fifo`, `round`, `random`,
  `sticky`), plus its retry budget (`retries`/`retryCodes`). It does not match
  anything itself.
- Route retry policy is stamped on every node of the route as the metadata keys
  `retry.max` (int) and `retry.codes` (string); absent or `retry.max <= 0`
  disables retries. Cuttle only carries the policy: x owns the retry loop, the
  replay buffer and the retry status matching.
- A node binds at most one provider and one provider model. `provider` is
  optional: a providerless node is a draft, skipped at compile time with a
  warning, and it may omit `model`. A node with a provider still requires a
  model, and `key`/`api` require a provider. `Node.Models`, `EffectiveModel`,
  logical models and `*` model fallbacks must not come back.
- `node.api` is `auto` by default. Auto matches the inbound protocol group
  (`chat`, `responses`, `anthropic`, `gemini`) to a configured provider API and
  falls back to the model's default API. A pinned `api` bypasses default
  resolution and requires the matching base URL.
- `node.key` is optional. When it is a provider-key id, the node builds only
  that key; when it is empty the node builds every enabled provider key and the
  route selector spreads across them. The id must exist on the node's provider.
- Disabled providers, disabled nodes, disabled entrypoints, providerless nodes
  and provider-disabled models are skipped at compile time. If every node is
  skipped, the request fails; never fall through to another route or send the
  client model upstream. A disabled entrypoint claims no model at all, so its
  models fall through to the next matching entrypoint; when every entrypoint is
  disabled the hop group has no entries, `apply` warns, and every request fails.
- Entrypoints without bindings compile against one shared zero-node hop. That
  hop carries the entrypoint's matcher (specificity decides whom it outranks);
  a draft therefore claims its models by specificity rather than by position.
  A draft entrypoint therefore makes `count_tokens` pass through too (no
  local estimate). An entrypoint estimates `count_tokens` locally when **any**
  of its bindings needs an estimate.
- Do not edit the sibling repositories (`../core`, `../x`,
  `../llm-api-converter`) as part of cuttle work. Publish a tag in the sibling
  repository, then bump the tagged dependency here; record that repository's
  commit separately.

## Gateway invariants

- The data-plane chain is public hello handler -> gateway auth -> count_tokens
  -> x forward. `GET|HEAD /api/hello` is exempt; every other path, including
  Anthropic `count_tokens`, requires a key when any key is configured.
- Open mode (no `gateway.keys`) must be a pass-through that does not parse the
  request.
- Accepted credentials are `Authorization: Bearer <value>`, `x-api-key`,
  `x-goog-api-key` and `api-key`. Any candidate may authenticate; a junk value
  in one header must not veto a valid value in another. Query-string keys are
  not supported.
- Attribution goes to the first enabled match in configuration order. Compare
  every candidate against every entry digest in constant time, including
  disabled entries; a disabled match only changes the failure reason
  (`missing`, `disabled` or `invalid`).
- A rejected request gets the fixed JSON 401 with
  `WWW-Authenticate: Bearer realm="cuttle"` and `Connection: close`. Never call
  the upstream and never log the credential; log only client IP, method, path
  and the failure reason. A malformed request head returns 400.
- The auth handler reads only the request head (1 MiB / 15s bound) and replays
  the exact head plus the framed body. It must yield exactly one request and
  then EOF: x's keep-alive loop would otherwise serve a second request on the
  same connection without re-entering the auth handler.
- `Gateway` keeps the compiled policy in an `atomic.Pointer`. SIGHUP and admin
  reloads swap it after the new hop group builds; a failed build keeps the old
  group and policy. Warn at apply time when every configured key is disabled.
- The authenticated gateway-key id travels only in the request context for
  stats. It is never added as an upstream header, and inbound credentials are
  stripped as before.
- Route retries are x's loop around `hop.Select`: every retry re-runs selection
  (so the strategy, backup flag and node marker pick the next node), marks the
  failed node, and is decided before any response byte reaches the client.
  Cuttle records one request row per client request and the final attempt's
  response. Never add a cuttle-level retry dispatcher or one row per attempt.

## Configuration invariants

- `config.Load` uses `yaml.KnownFields(true)`. Unknown fields must keep failing
  loudly; old `aliases`, route `match` and node `models` configs are rejected by
  design with no migration.
- Keep the `Load` order: decode → migrate entity ids and write the file back →
  `expandEnv` → `applyDefaults` → `Validate`. The write-back runs before
  expansion, so `${VAR}` placeholders are never persisted as resolved values; it
  copies the previous file to `<path>.bak-<unix>` first, writes the new file as
  `0600`, and never aborts the load on failure (warn only). A symlinked config
  path is skipped so the link survives and the real file keeps being edited.
  Validation runs after the rewrite, so a config rejected for an unrelated
  reason has already been rewritten on disk.
- Identity: every provider, provider key, node, route, entrypoint and gateway
  key carries an immutable `id` matching `^[a-z]{1,2}_[0-9a-z]{10}$` with the
  kind's prefix (`p`, `pk`, `n`, `r`, `e`, `gk`). After `MigrateIdentities` an id
  is required, globally unique across all kinds, and never changes. A name is
  never an id: `node.provider`, `node.key`, `route.nodes` and
  `entrypoints[].routes[].route` hold ids, and the entity lookups accept ids
  only.
- `name` is a display label: trimmed, non-empty, at most 64 runes, no `$` and no
  control characters, unique per kind (provider-key names unique per provider).
  `/`, spaces and non-ASCII are allowed. Names are editable at any time through
  the admin API; ids are not.
- A hand-written config may omit ids: migration derives them from the trimmed
  name (provider keys from provider id + `\x00` + key name), which is the only
  place a name determines an identity. A read-only config derives the same ids
  on every load; a hand-maintained file must keep its `id` lines when renaming,
  or the new name becomes a new identity and its history splits.
- Provider keys are identified by id: `keys` is a list of
  `{id, name, key, enabled}`. Names are display labels with the rules above;
  values must be non-empty and contain no `$` or control characters. `enabled`
  defaults to true.
- A node's `key` must be a configured provider-key id of its own provider; a
  dangling reference is a validation error. A pinned-but-disabled key is valid
  and the node is skipped at build time.
- Validation errors must name the offending provider, node, route or entrypoint.
- Defaults: gateway `:8787`, admin `127.0.0.1:8788`, session `12h`, remember
  `720h`, stats `stats.sqlite`, log `info`/`json`, capture `off`/`1048576`/`24h`,
  provider health `30s`/`5s`, node weight `1`, node API `auto` (stored as an
  empty string), route strategy `round`, probe interval `30s` and timeout
  `5s`.
- `CUTTLE_LISTEN` (`:8787`), `CUTTLE_ADMIN_LISTEN` (`127.0.0.1:8788`; the
  Docker image sets `:8788`) and `CUTTLE_ADMIN_PASSWORD` (unset) are first-run
  defaults: they are used only when a new config is generated. `CUTTLE_DATA`
  (default `<os.UserConfigDir>/cuttle`, falling back to the working directory
  with a warning) is the data directory used on every start and determines
  where an existing config is looked up or a missing one is generated. A
  set-but-empty `CUTTLE_DATA` is rejected.
- Config resolution: explicit `-c` must exist; otherwise
  `$CUTTLE_DATA/cuttle.yaml`, `/etc/cuttle/cuttle.yaml`, `./cuttle.yaml`, then
  generate at `$CUTTLE_DATA/cuttle.yaml`.
- A generated config writes an absolute `stats.path` under `CUTTLE_DATA`, the
  documented `168h`/`2160h` retention defaults, a bcrypt hash of the env
  password or a 32-character generated password, and empty topology lists. The
  generated password is printed once to stderr after the config write and before
  stats is opened. A trailing `\r\n` is trimmed from the env password.
- First-run generation uses `config.WriteNew` (`os.Link`, no overwrite). Losing
  a concurrent first-run race loads the winner's config instead of replacing it.
- A generated config writes `$CUTTLE_DATA/.cuttle-sessions-reset` before the
  config. `main` clears persisted sessions and removes the marker only after
  success; a failed or interrupted startup retries on the next start.
- An existing config with an empty `admin.passwordHash` stays admin-disabled.
  Env values that differ from a loaded config are ignored with a warning;
  matching values are silent.
- `admin.passwordHash` must not be added to `expandEnv`; bcrypt hashes contain
  `$`.
- `log.level` is live through SIGHUP and admin saves; `log.format` is fixed at
  startup and changing it at runtime only logs a restart warning.
- `log.level: trace` enables x header dumps that can contain client
  `Authorization`/`x-api-key` values; do not leave trace enabled in production.
- `config.Write` must stay atomic (temp file, `fsync`, rename, `0600`). Every
  config write, including an admin save and the loader's migration write-back,
  normalizes an existing file's permissions to `0600`.
- `example.yaml` must always load with the current schema: every entity carries
  an explicit valid id and every reference is an id, so a test load never
  rewrites the committed fixture.
- `gateway.keys` empty (absent or `[]`) leaves the data plane open. Any entry
  turns authentication on, including a list where every entry is disabled.
- Gateway keys carry `gk_` ids. Names are required, trimmed, at most 64
  characters, unique, and must not contain `$` or control characters. Values are
  required, trimmed, 8–512 characters, unique, must not contain `$` or control
  characters, and are rejected without echoing the value.
- `enabled` defaults to true. A disabled entry stays configured but never
  authenticates. An all-disabled list logs a warning at apply time and rejects
  every data-plane request.
- `config.Load` environment-expands gateway key values. Admin writes apply
  defaults and validation only and must not expand a literal `$`; a literal
  `$` is rejected so the next reload cannot reinterpret or fail on it.

## Admin API invariants

- Public routes: `GET /api/health`, `POST /api/login`, `POST /api/logout`.
  Everything else under `/api/` requires a session cookie. Health stays
  backward compatible and adds `statsMigrationError` only after a failed stats
  identity migration.
- `GET /api/events` is a WebSocket subscription under `requireAuth`. Validate
  `Origin` against `Host` (empty Origin is allowed for non-browser clients),
  accept `range`, `since` or `reset=1`, and push absolute snapshots. Close
  sockets with 4401 on logout or session expiry, 4408 when an open session
  exceeds `wsMaxAge`, and close them on shutdown.
- List endpoints return `[]` for empty results, never `null`.
- `GET /api/entrypoints/health` returns one row per enabled entrypoint with
  bindings, and `[]` when none (a draft and a disabled entrypoint are absent):
  each
  `bindings[]` row carries `index` (the configuration index), `routeId`,
  `routeName`, the marker-derived `eligible` and an optional `last` probe
  result, and the list is ordered by selection priority (probed bindings in
  configuration order, then probe-less ones). `active{routeId,fallback}` names
  the binding the next request uses: the first eligible one in that priority
  order, otherwise the first probed binding, with `fallback` true only when at
  least one binding has a probe and none of the probed bindings is eligible. The
  state is in-memory and separate from `GET /api/routes/health`; a failed probe
  never marks a node `dead`. The `/api/events` snapshot carries the same rows as
  `entrypointHealth` and omits the field when the list is empty.
- `GET /api/stats/series` is the session trend: `{"bucket":"<duration>",
  "points":[{bucket,requests,errors}]}`, sparse (only non-empty buckets), and
  built from the *same* `requestFilter` as `GET /api/requests` so the chart and
  the list cannot disagree. `bucket` defaults to `1h`, is rejected with `400`
  when unparsable and clamped to `1s..24h`. The failure definition is the
  request one (`status >= 400 OR error != ''`); attempts are not counted.
- `GET /api/attempts` lists the discarded upstream attempts of the window
  newest first, filtered by `from`/`to`, `route=<id>`, `node=<id>`,
  `provider=<id>`, `status=<code>`, `errorClass=<class>`, `limit` and `offset`.
  An attempt row is `stats.Attempt` plus resolved
  `providerName`/`nodeName`/`routeName` labels; it keeps its parent's `ts`,
  carries no client model (so there is no entrypoint filter) and is never a
  request row. `status` filters only a positive value, because an attempt that
  failed before a response stores `0` and `0` therefore means "any status".
  `GET /api/requests/{id}` carries its attempts as an `attempts` array and omits
  the key when there are none; `GET /api/requests` never carries the key.
- Create endpoints return `201 Created` with an empty body. The web client must
  tolerate empty success responses.
- Errors are JSON objects with an `error` string.
- Mutations go through `mutate`/`replaceLocked`: clone, apply, default, validate,
  reload the data plane, then write the config. Do not apply invalid config.
- Admin routes address entities by id: `/api/providers/{id}`, `/api/nodes/{id}`,
  `/api/routes/{id}`, `/api/gateway-keys/{id}`, including
  `/api/providers/{id}/test`, `/api/providers/{id}/models` and
  `/api/gateway-keys/{id}/rotate`. A create ignores or rejects a body id and
  mints one; an update rejects a body id that differs from the path; `name` is
  free to change and the id never does.
- `PUT /api/entrypoints` replaces the ordered list, keeps the id of an entry that
  carries one, and mints an id for an entry without one.
- `GET /api/entrypoints` returns the ordered list; `PUT /api/entrypoints`
  replaces the whole list. Order breaks ties between equally specific entries;
  it is not a simple priority — specificity wins.
- `GET /api/topology/positions` returns the shared layout map; `PUT` replaces it
  in one transaction. Reject empty IDs and maps above 10,000 entries; return
  `503` when the stats store is unavailable.
- `GET/POST /api/captures` and `DELETE /api/captures/{id}` manage bounded
  on-demand rules. Rules are in-memory, lost on restart, and capped at 1000
  uses / 1 hour.
- `GET /api/provider-usage` joins local rollups with per-key upstream
  balances/windows. It caches upstream results for 60 seconds (failures too);
  `refresh=1` bypasses the cache. Keys stay ordered, only masked previews are
  returned, disabled/no-key providers make no upstream call, and `generic` /
  `opencode-zen` return a note instead of querying.
- Deleting a route still referenced by an entrypoint must fail and list the
  referencing entrypoints by label and id. Deleting a node still referenced by a
  route must fail.
- Provider `type` and non-`generic` API base URLs are immutable through the
  admin API; the check compares ids, so a rename cannot bypass it. Delete and
  recreate, or edit the file offline.
- Provider keys are write-only: `GET` returns
  `[{id, name, keyPreview, enabled}]` and never a value. `keyUpdates` is
  addressed by key id: `{id,key}` replaces the value, `{id,name}` renames,
  `{id,enabled}` sets the flag, `{id,delete:true}` deletes (a missing id is
  rejected, and deleting a key pinned by a node of the same provider is
  rejected); an id-less `{name,key}` appends a key with a generated `pk_` id; a
  name may be deleted and re-added in one request. `keys` cannot be combined
  with `keyUpdates`. A full `keys` replacement preserves stored values when the
  field is absent, clears on an explicit `[]`, and merges by key id (an entry
  with an empty `key` whose id exists keeps the stored value).
- Usage accounts carry the key `name` and `enabled` beside the masked preview.
- Provider model overrides live in `provider.models.<id>.disabled`. They stay
  local, are merged into catalog responses, and must not invalidate the catalog
  cache.
- Gateway keys are write-only through `GET /api/gateway-keys`: only
  `keyPreview` is returned. The raw secret appears only in the `POST
  /api/gateway-keys` 201 body and the `POST /api/gateway-keys/{id}/rotate` 200
  body. `PUT /api/gateway-keys/{id}` changes `enabled` and may rename the label
  while keeping the id, and `DELETE` returns 204 and keeps usage history.
- `GET /api/config` exposes `gateway.readTimeout`, `gateway.userAgent`,
  `gateway.keysSet` and `gateway.authRequired`, never key values.
  `PUT /api/config` is a full replacement for the exposed fields. Write-only
  provider keys (per provider id), `gateway.keys` and the admin password are
  preserved when absent; `gateway.keys` clears only on an explicit `[]`; a
  non-empty list replaces the whole set and is validated without echoing
  values. Every entity follows one adopt-or-mint rule: a sent id is kept, an
  id-less entry adopts the stored id of the same trimmed name (so a provider
  deleted and re-added under the same name in one `PUT /api/config` keeps its
  id and history), and only a genuinely new entry is minted. A rename is not
  inferred from a name change, so send the id. A provider-key id that is not
  configured on that provider is rejected (`key id ... is not configured`).
  Fields the view does not expose (for example provider `userAgent` and
  `headers`) are not round-trippable through GET then PUT.
- `GET /api/gateway-key-usage` merges `key_rollups` with the current list:
  configured keys stay in order including zero usage, deleted keys are appended
  alphabetically with `configured:false`, and `keys` is never `null`. Return
  503 when stats are disabled.
- Gateway-key create is the deliberate exception to the empty-201 rule: the
  one-time secret must be in the response body.

## Stats invariants

- x node names stay `<route>/<provider>/<node>[/<key>]`;
  `stats.parseNodeName` depends on that shape. Every component is an entity id,
  so a rename never changes an x node name.
- Record the route, node, provider, client model, target model, status, duration
  and token counts for every request. `requests.provider/route/node/gateway_key`
  hold entity ids, never display names.
- Entity display names live in the never-pruned `entity_labels(kind, id, name)`
  table, upserted from the config on every apply. A deleted entity keeps its last
  label. Provider keys are not labelled there.
- The stats schema is version 2 (`PRAGMA user_version = 2`). `MigrateIdentities`
  copies an existing database to `<path>.v1.bak-<unix>` with `VACUUM INTO`,
  rewrites the v1 name values in `requests`, `rollups`, `key_rollups`,
  `probe_results` and the `topology_positions` prefixes to ids in one
  transaction, seeds `entity_labels`, then bumps the version. A failed backup
  aborts the migration. The copy needs free space equal to the database size
  (roughly 2× `stats.sqlite`). The gateway attempts the migration once per
  process with a bounded context; a reload never retries it. Success logs the
  backup path at info; a failure logs once at error and stays visible as
  `statsMigrationError` in `GET /api/health` until a later start succeeds. A
  fresh database is created at version 2 and never runs the rewrite.
  `migratableRef` treats a value matching `identity.Shape` as already an id, so
  a v1 name that looks like an id is deliberately left alone.
- Entrypoint attribution is query-time: resolve each row's `client_model`
  through the current entrypoint list. Never store an entrypoint column. The
  `?entrypoint=` filter follows the same specificity rule, so the globs of
  every more specific entrypoint shadow the selected one; the exclusion set is
  derived from the specificity order, not the file order. A disabled entrypoint
  is skipped on both sides, exactly as `ResolveEntrypointID` skips it, so its
  history reads as the entrypoint that matches now and `?entrypoint=<disabled>`
  returns no rows; re-enabling restores the old attribution.
- A row failed by a draft entrypoint has no `client_model` (no node ran, so no
  rewriter recorded one). It is therefore attributed to whichever entrypoint
  matches an empty model, normally the catch-all, and the draft's own filter
  shows nothing. This is accepted; do not "fix" it by storing an entrypoint
  column or by parsing bodies outside the node path.
- Graph keys use `entrypoint:<id>`; edges use the row's **recorded route id**
  (`entrypoint:<id>->route:<id>` or `->unrouted`), never the entrypoint's
  current route.
- `TopologyIncludes` keeps unrouted rows but drops rows whose route is gone, is
  not referencing the node, or whose provider does not match. Orphan nodes must
  show zero traffic.
- Old SQLite databases keep an inert `logical_model` column. Do not read or
  write it, and do not require a destructive migration for it. The v2 identity
  rewrite is the one explicit, backed-up exception to "no destructive
  migration".
- The graph emits `entrypoint:<id>`, `route:<id>`, `node:<id>` and
  `provider:<id>` keys; rows without a route use the literal `unrouted` key.
  Keep the web graph and stats tests aligned.
- The graph also counts discarded attempts beside requests: `attempts` is one
  per `request_attempts` row, `retriedRequests` counts distinct parents per
  graph key, `attemptStatus` is attempts by status, and `failureStatus` is
  final failed parent rows by status (`"0"` for a failed dial, so a node with
  retries disabled still has a number). Attempts obey the same `RowFilter` and
  reach `provider:<id>`, `route:<id>`, `node:<id>` and their edges; entrypoint
  nodes get the failure counts but no attempt counters, because an attempt
  carries no client model.
- Node-forwarded responses carry `X-Cuttle-Request-ID` equal to the stats
  `requestId` (the x `sid`). Gateway-generated 502/503 responses and request-side
  failures without a response are a documented v1 gap.
- Captures live in `request_captures` beside `requests`. `stats.capture.mode`
  is a ladder, `off < header < errors < sample`: `off` creates nothing, and
  from `header` upward every recorded request gets a row; the rung only
  decides bodies (`header` none, `errors` failures only, `sample` a random
  subset), and rules override the policy for bodies. The header snapshot is
  synthesized by the recorder at record time, not through the body-capture
  session lifecycle, so unrouted requests get one too and `maxSessions` is
  not consumed. Every header is captured by default, credentials included and
  not special-cased; `capture.headerNames` is a narrowing list (empty/absent
  means every header, non-empty keeps exactly those names). The four maps
  (`requestHeaders`, `requestHeadersForwarded`, `responseHeadersOriginal`,
  `responseHeaders`) are clipped together at 16 KiB, a clip appends
  `headerSnapshot` to `truncatedFields`, and the forwarded side carries the
  provider key whenever that header is listed because `build.go` injects it.
  `maxBytes` bounds each preview field and `capture.retain` bounds rows;
  apply warns when `capture.retain > retainRequests`. `captured=1` means
  "has body previews" (`hasBodyCapture`); `hasCapture` still means a capture
  row exists.
- Rollups store `cached_tokens`; `Store.ProviderUsage` aggregates them by
  provider for the Usage page. The column is additive; old rollup rows read 0
  cached tokens and are not backfilled.
- `requests.gateway_key` and the `idx_requests_gateway_key_ts` index are added
  by `ensureColumns`; old rows read as empty. The column holds the gateway key
  id, and `Filter.GatewayKey` maps to `GET /api/requests?key=<id>` (exact id).
- `requests.retries` is additive (`INTEGER NOT NULL DEFAULT 0`) and counts extra
  upstream attempts only: `0` means the first attempt served the request. One
  `requests` row per client request; discarded attempts go to `request_attempts`
  and never to `requests`/`rollups`. Body capture keeps the final attempt only,
  selected through the rewriter's `attempt` metadata.
- `requests.subagent` (`INTEGER NOT NULL DEFAULT 0`) and
  `requests.subagent_source` (`TEXT NOT NULL DEFAULT ''`) are additive and are
  filled at record time from the client headers by `internal/agent`, never
  through `stats.Facts` (a request that fails before a node must still carry its
  class). The source is a fixed label (`claude_code`, `opencode`, `codex`) and a
  row never stores a raw header value. Filter with `Filter.Subagent`
  (`GET /api/requests?subagent=1|0`); pre-upgrade rows read `0`/`''` and are not
  backfilled.
- Hourly `key_rollups` (bucket + gateway_key id) store per-key requests, errors
  and token counters. Insert them only for authenticated requests, in the same
  transaction as `rollups`. `Cleanup` deletes them with the same
  `retainRollups` cutoff.
- No backfill: pre-upgrade rows and rollups have no key. Rejected 401 requests
  are not recorded; locally answered `count_tokens` requests produce no usage
  row either.
- `Store.KeyUsage` aggregates `key_rollups`; the admin layer joins labels by key
  id (config first, then `entity_labels`) and appends deleted key names with
  `configured:false` so history survives deletion.
- The live monitor tails `requests` by `seq`, a monotonic counter stored in
  `request_seq`, never by `ts` or `rowid`; a long request can complete after
  its start time, and retention can reuse rowids. `GraphAggregate` seeds the
  window and `ForEachRequestAfter` reads new rows. Deduplicate by request ID
  so a replaced row cannot double count. `request_attempts` reuses its parent's
  `seq`, so `ForEachAttemptAfter` tails attempts with the same watermark and
  they are deduplicated by `(request_id, attempt)`; the two tails keep separate
  cursors, because a commit landing between the two reads would otherwise let
  one table's cursor skip the other's row at the same sequence.
- A live snapshot is cumulative from a fixed `since`. Counts and tokens are
  monotonic between resets; P50/P95 are percentiles over the same window and
  may move either way. Error samples are bounded to 200, and cached
  percentile keys are not re-materialized on every tick.

## Web invariants

- Types in `web/src/api/types.ts` mirror the Go JSON shapes. Use `entrypoints`,
  not `aliases`; a node has `model: string`, not `models`. Every entity type
  carries its immutable `id`, and every association field (`Node.provider`,
  `Node.key`, `Route.nodes`, `Entrypoint.routes[].route`,
  `RouteNodeHealth.providerId`) holds an id, with the field's doc comment saying
  so. A route binding is inline config: it carries no id.
- Ids are what the console sends and keys by: graph and edge ids are
  `provider:<id>`, `node:<id>`, `route:<id>`, `entrypoint:<id>`; selects store
  ids and show names; filters, detail links and the Sessions `?key=` query carry
  ids; React keys and lookups use ids. Display labels come from config names or
  the backend `providerName`/`nodeName`/`routeName`/`gatewayKeyName` fields,
  never from a name-keyed lookup.
- Every entity form has an editable `name` field with a "display only, safe to
  change" hint; ids are never editable. A rename keeps the id.
- `Provider.keys` is a masked `[{id, name, keyPreview, enabled}]` view; create
  and update payloads use the separate `ProviderKeyInput` (optional `id`). The
  provider form edits named key rows and the node form has a pinned-key select
  holding key ids; the create modal takes one name and value per key.
- Admin UI source strings are Chinese and translated through
  `web/src/locales/en-US.ts`. Add both sides for new text.
- Status hints and compact actions are glyphs, grouped consistently without
  mixing icon-only and text buttons in the same row: statuses render through
  `StatusHint`, and list-card row actions, compact toolbar triggers (add,
  refresh, capture), and inline micro-actions (copy, clear, reorder) render
  through `IconAction` with their localized string on the tooltip and on
  `aria-label`. Kept as text (or icon + text) as cohesive groups: form and
  dialog footers (`保存`/`删除`/`断开`/`开始捕获`/`确定`/`取消`/`关闭`/`登录`),
  full-width form add bars (`添加 key`/`添加路由绑定`), stacked sidebar chrome
  controls (theme, language, `退出`), mode/reset controls (`编辑`/`重置统计`),
  an alert's action (it reads as part of the sentence), numbered badges, and
  every data tag.
- A status glyph that is the only carrier of its status stays a tab stop
  (`<StatusHint focusable />`) so a keyboard user can focus it and read the
  tooltip; a hint that repeats per row (the `已截断` preview hints) is not a tab
  stop, so a long list does not add a long run of tab stops.
- List pages use the shared `ListPage`/`ListCard` single-column layout. The
  navigation is a Drawer at every width.
- Entrypoints reorder with up/down controls and save the whole list; routes no
  longer have order controls.
- The topology has monitor and edit modes. Monitor mode must not allow node
  dragging. Monitor mode hides the endpoint dots by opacity, because the handles
  must stay mounted: React Flow measures them to anchor the edges. Selection must not change node size, and the detail panel stays
  hidden until a node or edge is selected. Positions are persisted server-side
  in the `topology_positions` table (shared by all admins) and mirrored to
  `localStorage` as a backup/fallback. Time presets are
  `1m, 5m, 15m, 30m, 1h, 6h, 12h, 24h`.
- The topology monitor uses the `/api/events` WebSocket, not polling. The time
  preset sets the initial lookback (`since = now - range`); Reset clears the
  display and reconnects with `reset=1`; the status shows the last update and
  the session start.
- The node panel merges the window's sessions with the discarded attempts,
  newest first, listing a request before its own attempts. An attempt card
  (`重试尝试`) opens its parent request's detail through `getRequest`, because an
  attempt has no row of its own. An entrypoint panel fetches no attempts: the
  admin API cannot filter attempts by entrypoint. The request detail drawer
  (shared with the Sessions page) lists the loaded `attempts` array under
  `上游尝试` and omits the section when there are none. The dead badge keeps
  `aria-label="dead"` and its `title` is `deadTitle(metrics)` (shared with the
  topology node, which falls back to the plain `dead` when the window has no
  failure data) — `失败 N（429×2, 503×1）· 重试丢弃 M · 最后 03:00:16 429`, a
  section with a zero count omitted, `最后 …` only when the window has a
  timestamp, and `窗口内没有失败记录` when the window has neither.
- Requests show client model and target model; there is no logical model.
- The navigation labels the `gateway-keys` page `密钥` between Entrypoints and
  Sessions. The page heading, dialogs and Sessions filter keep `网关密钥`. It
  shows the open-data-plane and all-keys-disabled alerts, 24h/7d/30d usage,
  enable switches, rotate and delete.
- Overview animations share one toolbar switch persisted in `localStorage`
  (`cuttle.animation`). Off stops node icon flashes and edge light dots without
  pausing metrics. The node flash is one-shot; do not reintroduce the card ring.
- Create and rotate open the one-time secret dialog; the raw key is never kept
  in list state or rendered anywhere else. The dialog must say the value is
  shown only once.
- Sessions (the Requests page) has a `网关密钥` exact-id filter that shows key
  names, labels rows with `key:<gatewayKeyName>` and shows the key label in the
  detail.
- The Sessions body-capture filter (`captured=1`) and its `已捕获正文` badge
  read `hasBodyCapture` ("has body previews"), not `hasCapture`; a headers-only
  snapshot has `hasCapture` true and `hasBodyCapture` false.

## Testing

- Add or update tests with every behavior change. Do not weaken assertions to
  make a change pass.
- Config fixtures must use the current schema and carry ids and id references.
  Gateway tests use local `httptest` upstreams and need no real API keys.
- Useful focused commands:

```bash
GOWORK=off go test ./internal/config -count=1
GOWORK=off go test ./internal/gateway -run TestEntrypoint -count=1
GOWORK=off go test ./internal/admin -run TestEntrypoint -count=1
GOWORK=off go test ./internal/stats -count=1
```

- Run the full Go gate and the web gate before claiming completion. If the web
  bundle changed, rebuild it before the final Go build.
- There are no browser visual regression tests; state clearly when UI behavior
  was verified only by TypeScript, Vitest and HTTP checks.

## Commits and plans

- Commit after each completed plan task, including the task's Implementation
  record in the same commit. Keep records in the plan file; do not rely on chat.
- Never push unless the user explicitly asks.
- Use conventional commit messages, for example `feat(web): ...`,
  `fix(stats): ...`, `refactor(backend)!: ...`, `docs: ...`.
- Do not mix unrelated workspace changes into this repository's commits.
  Workspace memory changes belong in `/root/code/go-gost` as a separate commit.
- When work spans sibling repositories, record and commit each repository's
  contribution separately.
- Code, comments, docs and commit messages are English. UI strings are the
  exception described above.

## Subagents

- Never pass a `model` when dispatching a subagent: it must inherit the current
  model.
- Never pass `sessionID` to resume an old subagent session: start a new session
  and restate the context and report paths.

## Gotchas

- A draft entrypoint with `*` claims only models no more specific (or equally
  specific, earlier-listed) entrypoint matches — the specificity rule now outranks
  a `*` draft regardless of its listed position. It does not blackhole more
  specific entries; those blackhole themselves only with an equal-specificity
  claim. Fix its route or delete it.

- `internal/admin/dist` is ignored but required by `go:embed all:dist`. A plain
  `go build` fails on a fresh checkout until the web bundle is built.
- WebSocket `/api/events` needs `ws: true` in the Vite proxy and Upgrade
  forwarding plus `Host` preservation in a reverse proxy, or the Origin check
  rejects the handshake.
- Route variants multiply hop entries and rewriters by inbound protocol. Build
  one route plan and register rewriters from that plan; never recompute the
  target API separately, or path, body protocol and stats can diverge.
- Route retries require `github.com/go-gost/x` `v0.31.1` or newer (the version
  pinned in `go.mod`): the retry loop, the 32 MiB replay buffer and the
  `retry.max`/`retry.codes` node metadata all live in x. `v0.31.1` also carries
  the retry marker fix: an exhausted retry budget keeps the node marked even
  when the retry code is outside `failCodes`. An older tag ignores that
  metadata silently or clears the marker after the last attempt. The whole
  retry work is on x `master` as of `v0.31.1`. The Go gate still runs with
  `GOWORK=off` inside the parent workspace, so the tagged module is what gets
  built and tested.
- Recording discarded attempts requires a newer `github.com/go-gost/x` that
  emits the `http.attempts` recorder field; with the pinned `v0.31.1` the
  attempt lists stay empty, the attempt counters read zero, and cuttle behaves
  exactly as before.
- Admin config writes require a writable config file. With a Docker `:ro` mount,
  console edits fail; edit the host file and send `SIGHUP`. Such a hand-written
  file must keep its `id` lines when renaming: dropping one changes the derived
  identity, so history and topology positions no longer follow the entity.
- The loader migrates a config that is missing ids and writes it back, keeping
  `<path>.bak-<unix>`. The rewrite drops YAML comments and formatting, runs
  before validation, and is skipped with a warning when the config path is a
  symlink (replacing the link would detach the hand-maintained target). The
  write-back needs a writable *directory*, not a writable file: a `chmod 400`
  file in a writable directory is still rewritten and re-chmodded to `0600`.
  Startup and SIGHUP log the backup at info and a skip/failure as a warning.
- First-run config and stats live in `$CUTTLE_DATA` (default
  `<os.UserConfigDir>/cuttle`; the Docker image sets `/data`). The Docker image
  uses `CMD ["serve"]`; its `CUTTLE_ADMIN_LISTEN=:8788` is a first-run default,
  not an override for an existing config.
- The generated admin password is printed only on the first run. If it is lost,
  replace `admin.passwordHash` with `hash-password` output or delete the config
  (destructive; persisted sessions are cleared on regeneration).
- `replaceLocked` reloads the data plane before writing the file. A write
  failure can leave memory ahead of disk; do not treat the two steps as one
  transaction without reviewing that path.
- Provider catalogs are cached in the admin layer (10 minutes, last-good,
  singleflight). Model-only changes must not invalidate the cache.
- OpenCode catalogs are keyless. Sending an invalid `Authorization` header makes
  them return 401; `x-api-key` is ignored.
- Docker builds use the `cuttle` directory as context. Dependencies are
  downloaded from the module proxy at the tags in `go.mod`; the workflow no
  longer checks out sibling repositories.
- The demo under `/tmp/cuttle-demo.yaml` is local-only and may contain real
  keys. Never copy it into the repository.
- OpenCode Zen has no per-key balance API: its Usage card must link to
  `https://opencode.ai/console` instead of querying. OpenCode Go's windows are
  at `/zen/go/v1/usage` (legacy bases) or `/inference/go/v1/usage` (inference
  bases); CommandCode uses `resetAt` (Unix time) while OpenCode Go uses
  `resetsAt` (RFC 3339).
