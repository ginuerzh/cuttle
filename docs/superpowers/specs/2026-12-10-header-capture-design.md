# Design: per-request header snapshots

## Intent

The Sessions page shows a capture only for requests that matched
`stats.capture.mode: errors`, `sample` or an on-demand rule, and `mode`
defaults to `off`. In practice that means the field reports that matter
most for triage — which headers the client sent, what cuttle forwarded,
what the upstream answered — are missing exactly when a request is worth
looking at, and turning capture on to get them also stores prompt bodies
that operators do not want at rest.

Header snapshots should always be available (unless capture is off), the
body policy should stay a separate decision, and each snapshot should keep
both sides of every direction so the difference between "what the client
sent" and "what the upstream received" is visible without guessing.

The maintainer chose the surface: `stats.capture.mode` becomes a ladder
whose rungs differ only in how bodies are stored, plus an additive
`stats.capture.headerNames` list for headers outside the built-in set.

## Goals

- `stats.capture.mode` becomes a level: `off < header < errors < sample`.
  From `header` upward every recorded request gets an allowlisted header
  snapshot; the rung only decides which bodies are stored.
- `header` stores no bodies at all. `errors` stores bodies for failures.
  `sample` stores bodies for a random subset. Headers are stored in all
  three regardless.
- `off` still creates nothing.
- The snapshot keeps request headers before and after cuttle/x rewrites,
  and response headers as received and as delivered.
- `stats.capture.headerNames` adds headers on top of the built-in list.
  Empty (the default) means the built-in list only.
- On-demand capture rules keep working in every mode: a rule matching a
  request still captures bodies for it, in the same row.
- The Sessions filter and badge stay meaningful in every mode.
- No sibling-repository change and no `go.mod` bump.

## Non-goals / anti-goals

- No body capture in `header` mode, no sampling of header snapshots, no
  per-request opt-out.
- No header search, filter or aggregation in the admin API.
- No change to how `request_captures` bodies are buffered, truncated or
  hashed, and no change to `Manager.Start`, `Offer` or `Finish`.
- No new retention knob and no per-row retention.
- No second allowlist dimension per mode: one list serves every mode and
  the discarded-attempt rows.

## Constraints and current behavior

- `internal/config/config.go:102-107` — `Capture` holds `Mode`,
  `SampleRate`, `MaxBytes`, `Retain`; defaults at `:616-628`, validation
  at `:1055-1068`. `mode` is validated against `off`, `errors`, `sample`.
- `internal/capture/capture.go:182-237` — `Manager.Start` checks rules
  first, then `errors`, then `sample`; the session carries a `reason`
  (`rule:<id>`, `mode:errors`, `mode:sample`) and `OnError`. It is bounded
  by `maxSessions` (1000) and `maxTotalBytes` (64 MiB). In `errors` mode a
  session is opened for **every** request and buffered, then the row is
  discarded if the request did not fail (`recorder.go:209-212`).
- **`Manager.Start` has exactly one caller**:
  `internal/rewriter/rewriter.go:226`, on a request-direction body
  rewrite. A request that never reaches a node — draft entrypoint,
  zero-node hop, gateway-generated 502 — never opens a session.
- `internal/capture/capture.go:242-337` — `Offer` buffers body previews and
  feeds the sha256 hashers for a live session; `Finish` returns that
  session's `Capture` and deletes it.
- `internal/stats/recorder.go:199-212` — the recorder takes the `Capture`
  from `Finish`, fills the header maps and drops an `OnError` capture for a
  request that did not fail. `Record` runs for every recorded request.
- `internal/stats/headers.go:12-62` — a pure allowlist: 13 exact names plus
  `anthropic-ratelimit-*` and `x-ratelimit-*`, and `captureHeaders` copies
  only names where `allowedHeader` is true. **There is no denylist**; a
  credential header is excluded because it is not on the list, not because
  it is blocked. `internal/stats/recorder_test.go:386-393` pins that the
  default list excludes `authorization` and `set-cookie`.
- `internal/stats/requestcontext.go:49-59` — `clientRequestHeaders`
  prefers `HTTP.OriginalRequest` and falls back to `HTTP.Request`; it is
  the "before" side used today for the one header map that exists.
- `internal/stats/store.go:240-...` — `request_captures` schema;
  `:359-365` `ensureColumns` for the additive columns; `:1145-1167`
  `PutCapture` upsert; `:1091` and `:1111` derive `captured` from
  `EXISTS(SELECT 1 FROM request_captures ...)`; `:1352-1376` `Cleanup`
  prunes captures by `created_at`.
- `x/recorder/recorder.go:67-98` — `HTTPRecorderObject` carries
  `Request`/`Response` plus `OriginalRequest`/`OriginalResponse`, each with
  an `http.Header` (`:37-48`).
- `x/internal/util/forwarder/sniffer_http.go:631-635` — originals are
  captured only when `hasReqRewrite`/`hasRespRewrite` hold; `:675-681`
  clones the pre-rewrite request headers.
- `internal/gateway/build.go:665` sets `RequestHeader["Accept-Encoding"]`
  unconditionally and `:701-702` sets both request and response body
  rewrites, so a request that reaches a node arrives at the recorder with
  `OriginalRequest` and `OriginalResponse` populated. This is a
  load-bearing dependency of the before/after pair, not an accident.
- `internal/gateway/build.go:637-641` injects the live provider key into
  the forwarded request headers (`Authorization`, `x-api-key`,
  `x-goog-api-key`, `api-key` per provider type). The forwarded side of the
  request snapshot therefore **contains a usable credential whenever that
  header is added to the list**. This is accepted: cuttle is deployed as a
  server and the database is the operator's responsibility, and the
  credential headers are exactly what an auth failure needs. They are not
  on the built-in list, so storing them is always an explicit act.
- Verified on 2026-12-10 against a local fake upstream:
  - a routed request with `mode: sample` stored `requestHeaders.user-agent`
    as the client's `hdr-probe/1.0`, not the upstream User-Agent injected by
    `build.go:651`, which is only possible when `OriginalRequest` is present;
  - `authorization` (sent as `Bearer sk-...`) and `set-cookie` (returned by
    the fake upstream) never reached the capture under the built-in list;
  - an **unrouted** request (draft entrypoint, 502, no node, so
    `Manager.Start` was never called) still recorded `uri`, `method`,
    `userAgent` and `clientIp`. Those fields are only readable from
    `ro.HTTP`, so the recorder has the request headers for unrouted rows
    too.
- `web/src/pages/Requests.tsx:333` renders the "仅捕获" filter (`captured=1`)
  and `:389` the "已捕获" tag from `hasCapture`; `web/src/components/
  RequestDetail.tsx:174-196` already renders request and response header
  maps; `web/src/pages/Settings.tsx:98-101` is the mode select.
- `docs/reference.md:693-721` documents the capture table and the
  allowlist, including the now-wrong "Authorization, cookie, set-cookie and
  API-key headers are never stored". `AGENTS.md` still claims "Never
  capture headers", which `5f0384c3` already made false.

## Approaches considered

**A. Two columns on `requests`, gated by a new `capture.headers` key.**
Cheapest write path and the snapshot would follow `retainRequests`.
Rejected on the maintainer's call: it adds a second config surface when
`capture.mode` already expresses "what to record", and it splits header
diagnostics away from the capture view that already renders them.

**B. `capture.mode` as a ladder, stored in `request_captures`.** Chosen
(after the maintainer asked whether `header` would still capture error
bodies — it would not, and a manual rule is no substitute for a standing
policy). The rungs differ only in the body policy, which is what an
operator actually wants to choose. Existing modes keep their meaning and
gain headers they did not have.

Alternatives dropped: a separate `request_headers` table (one more table,
cleanup path and write for nothing), and two independent switches
`mode` + `headers` (rejected because the maintainer wanted the single
existing knob).

## Design

### Mode semantics

| mode | header snapshots | body previews | capture rows |
| --- | --- | --- | --- |
| `off` (default) | none | none | none |
| `header` | every recorded request | none | every request |
| `errors` | every recorded request | failures only | every request |
| `sample` | every recorded request | random subset | every request |

From `header` upward every recorded request gets a row; the rung only
decides which rows carry bodies. An operator who wants headers everywhere
and bodies on failure sets `errors`, which is today's value — no new
vocabulary for the common case. `header` exists for deployments that must
not store prompt content at all.

Rules are evaluated before the mode and are unchanged: a matching rule
always buffers bodies and keeps headers, so any mode plus a rule gives
"headers everywhere, bodies on demand" in a single row.

### Where the snapshot is built

Header capture does **not** go through the session lifecycle. `Start` is
only reached from the body rewriter, so building it there would leave every
unrouted request without a snapshot and would put every concurrent request
into `maxSessions`, where a burst of long SSE requests could exhaust the
session budget and starve an on-demand rule's body capture.

The recorder synthesizes it instead. `Record` already runs for every
recorded request and already has `ro.HTTP`:

```go
cap, ok := r.capture.Finish(req.SID)      // body capture, unchanged
if !ok && r.capture.HeadersEnabled() {    // policy mode != "off"
    cap = &capture.Capture{Reason: "mode:" + mode, CreatedAt: now}
}
if cap != nil && cap.OnError && !failed {
    // errors mode: keep the header snapshot, drop the buffered bodies.
    cap = &capture.Capture{Reason: cap.Reason, CreatedAt: cap.CreatedAt}
}
```

`HeadersEnabled()` reads the same policy `SetPolicy` already stores, so no
per-request state is added: `maxSessions`, `maxTotalBytes`, `Start`,
`Offer`, `Finish` and the rules-first ordering are untouched, and a rule
and a mode can never produce two rows for one request. The `OnError` branch
is the ladder's one behavioral change: a successful request in `errors`
mode now keeps a headers-only row instead of being discarded (its buffered
bodies are dropped).

### Header snapshots

Four maps, two directions, both sides. The existing two keep their source
and their JSON names so nothing that reads them breaks:

| JSON field | source | meaning |
| --- | --- | --- |
| `requestHeaders` | `clientRequestHeaders(&ro)` | client → cuttle (before) |
| `requestHeadersForwarded` (new) | `ro.HTTP.Request.Header` | cuttle → upstream (after) |
| `responseHeadersOriginal` (new) | `ro.HTTP.OriginalResponse.Header` | upstream → cuttle (before) |
| `responseHeaders` | `ro.HTTP.Response.Header` | cuttle → client (after) |

All four go through `captureHeaders`, so the list and its semantics apply
to every side. The response pair is stored even though only the request
pair was asked for: the code path is identical, `OriginalResponse` is
populated whenever a node ran, and "which headers did cuttle change" is the
same question in both directions.

### The header list

`captureHeaders` keeps its allowlist shape — no denylist is introduced, so
a name is stored if and only if it is listed. Two sources feed the list:

- the built-in names (today's 13 plus `accept-encoding`, `accept` and
  `anthropic-beta`: the first is the header behind the zstd/SSE incident
  recorded in project memory, and both change upstream behavior);
- `stats.capture.headerNames`, trimmed and lower-cased, added on top.
  Empty (the default) means built-in only. Names are additive, never
  replacing, so an operator cannot lose `content-type` by configuring one
  custom header.

Credential headers are absent from the built-in list but can be added:
`authorization` and `x-api-key` on the forwarded side carry the provider
key (`build.go:637-641`) and `cookie`/`set-cookie` carry client state. That
is a deliberate, explicit opt-in — cuttle is a server, the database belongs
to the operator, and an auth failure is often exactly what needs
inspecting. `docs/reference.md` must say so plainly instead of promising
that credentials are never stored, and `AGENTS.md` must drop "Never capture
headers" in favour of "the built-in list excludes credentials; adding one
is an explicit operator decision".

The list is shared by every mode and by the discarded-attempt rows
(`recorder.go:87`); a per-mode list would make the same request show
different headers depending on policy.

### Nil and empty handling

- `ro.HTTP == nil` — the recorder saw no HTTP request at all — writes no
  snapshot; `hasCapture` stays false.
- `OriginalRequest`/`OriginalResponse` are nil-guarded; on a path that
  configured no rewrite the "before" side is simply absent.
- If all four maps come out empty and the capture carries no bodies, no row
  is written. An all-empty snapshot answers nothing and would only inflate
  `request_captures`.
- For an unrouted request the "before" and "after" request maps are both
  the inbound headers, which is correct: nothing was rewritten.

### Storage

`request_captures` gains `request_headers_forwarded`,
`response_headers_original` and `has_body`, all via `ensureColumns` and all
`NOT NULL DEFAULT ''` / `0`, so an old database opens unchanged and old
rows read as "no forwarded headers, no body".

`has_body` is set by `PutCapture` from whether any body-preview column is
non-empty. The ladder makes every request in `header`/`errors`/`sample`
produce a row, so the old `captured` meaning would match everything:

- `captured=1` now means **has body previews**, which keeps the filter
  useful.
- `Request.hasCapture` keeps its meaning (a capture row exists) and a new
  `hasBodyCapture` carries the body answer; the console badges and filters
  on the latter.

This narrows `captured=1`. Its only consumer is the console in this
repository, and the old meaning would match every row in three of the four
modes.

### Retention

Capture rows keep following `capture.retain` (24h default) while their
request rows follow `retainRequests` (168h). With headers on by default a
snapshot disappears six days before its request does. Rather than
introduce a second retirement clock, the data-plane apply path
(`internal/gateway/gateway.go:421-424`, which already sets both the policy
and the capture retention on every load and reload) warns once per apply
when `capture.retain > retainRequests`, because a snapshot outliving its
request row is unreachable; `docs/reference.md` tells an operator to match
the two. The two header maps measured 200 bytes of JSON for a typical chat
request (64 request, 136 response), so a row is a few hundred bytes with
SQLite overhead: a week of 10k requests a day is tens of megabytes, not
gigabytes.

### Console

- Settings: the mode select gains `header`, every option gets a one-line
  description of what it stores, the section heading stops calling this
  feature "错误捕获" since `header` has nothing to do with errors, and a new
  field edits `capture.headerNames`.
- Sessions: the filter label becomes "仅捕获正文" and the tag becomes
  "已捕获正文"; both read `hasBodyCapture`.
- Request detail: the existing header sections become side-by-side pairs
  with a marker on values that differ between the two sides, and the
  sections stay hidden when a side is absent.

## Testing

- `internal/capture`: `HeadersEnabled` follows the policy mode; rules,
  `errors`, `sample` and `off` keep selecting the same requests; no session
  is opened for a request that only needs headers (so `maxSessions` is not
  consumed).
- `internal/stats`: a `header`-mode routed request persists a header-only
  row; a successful request in `errors` mode keeps its headers and loses
  its bodies; an **unrouted** 502 gets a snapshot; a dial failure keeps the
  request side and drops the response side; the default list still excludes
  `authorization` and `set-cookie`; adding `authorization` to
  `headerNames` stores it; a rule produces one row with both bodies and
  headers; `has_body` distinguishes the two kinds of row and `captured=1`
  returns only body rows.
- `internal/config`: the four modes validate, `header` included, an unknown
  mode still fails, `headerNames` is trimmed and lower-cased and rejects
  empty/control characters, and the `capture.retain > retainRequests`
  warning fires.
- `web`: the detail drawer renders both sides and marks a changed value;
  the Sessions filter sends the narrowed query.
- End to end: one request through a local upstream with `mode: header`
  shows a before/after pair that reflects the `Accept-Encoding` drop that
  `build.go:665` performs — that header is the cheapest proof the "after"
  side is the forwarded request and not a copy of the inbound one.

## Left to the builder

- Whether `has_body` should be backfilled for existing rows. It is derived
  data, so a one-shot `UPDATE` on open is acceptable; leaving old rows at
  `0` only loses the badge for captures made before the upgrade.
- Exact labels and layout of the before/after header pairs in the drawer.
- Whether `headerNames` should also accept a prefix form (for example
  `x-corp-*`); the built-in list has two prefixes, and a plain name list
  may be enough for operators.
