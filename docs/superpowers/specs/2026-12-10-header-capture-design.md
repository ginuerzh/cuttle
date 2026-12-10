# Design: default header snapshots on every request

## Intent

The Sessions page shows a capture only for requests that matched
`stats.capture.mode: errors`, `sample` or an on-demand rule, and
`mode` defaults to `off`. In practice that means the field reports that
matter most for triage — which headers the client sent, what cuttle
forwarded, what the upstream answered — are missing exactly when a
request is worth looking at, and turning capture on to get them also
stores prompt bodies that operators do not want at rest.

The gateway should keep a small allowlisted header snapshot for **every**
request, with the bodies still governed by the existing opt-in capture
policy, and it should keep both sides of each direction so the difference
between "what the client sent" and "what the upstream received" is
visible without guessing.

The maintainer chose the surface: a new value on the existing
`stats.capture.mode` (`header`) so `off`, `errors` and `sample` keep
their behavior, rather than a second config key.

## Goals

- `stats.capture.mode: header` records an allowlisted header snapshot for
  every recorded request and buffers no bodies at all.
- The snapshot keeps request headers before and after cuttle/x rewrites,
  and response headers as received and as delivered.
- `off`, `errors` and `sample` keep selecting exactly the requests they
  select today. The allowlist itself grows for every mode, so the stored
  header maps of a failure or sample capture gain the new names; that is
  the one intended behavior change outside `header` mode.
- On-demand capture rules keep working in every mode, including `header`:
  a rule matching a request still captures bodies for it, in the same row.
- The Sessions filter and badge stay meaningful in every mode.
- No sibling-repository change and no `go.mod` bump.

## Non-goals / anti-goals

- No body capture in `header` mode, no sampling of header snapshots, no
  per-request opt-out.
- No new grant of raw headers: the allowlist and the redaction rule
  (`Authorization`, cookie, set-cookie, API-key never stored) stay.
- No header search, filter or aggregation in the admin API.
- No change to how `request_captures` bodies are buffered, truncated or
  hashed, and no change to `Manager.Start`, `Offer` or `Finish`.
- No new retention knob and no per-row retention.

## Constraints and current behavior

- `internal/config/config.go:102-107` — `Capture` holds `Mode`,
  `SampleRate`, `MaxBytes`, `Retain`; defaults at `:616-628`, validation
  at `:1055-1068`. `mode` is validated against `off`, `errors`, `sample`.
- `internal/capture/capture.go:182-237` — `Manager.Start` checks rules
  first, then `errors`, then `sample`; the session carries a `reason`
  (`rule:<id>`, `mode:errors`, `mode:sample`) and `OnError`. It is bounded
  by `maxSessions` (1000) and `maxTotalBytes` (64 MiB).
- **`Manager.Start` has exactly one caller**:
  `internal/rewriter/rewriter.go:226`, on a request-direction body
  rewrite. A request that never reaches a node — draft entrypoint,
  zero-node hop, gateway-generated 502 — never opens a session.
- `internal/capture/capture.go:242-311` — `Offer` buffers body previews
  and feeds the sha256 hashers; it only runs for a request that has a
  session.
- `internal/capture/capture.go:318-337` — `Finish` returns the buffered
  `Capture` for a session and deletes it.
- `internal/stats/recorder.go:199-212` — the recorder takes the `Capture`
  from `Finish`, fills the header maps and drops an `OnError` capture for
  a request that did not fail. `Record` runs for every recorded request.
- `internal/stats/headers.go:12-62` — the allowlist (13 exact names plus
  `anthropic-ratelimit-*` and `x-ratelimit-*`), `captureHeaders` and
  `allowedHeader`. `internal/stats/recorder_test.go:386-393` pins that
  `authorization` and `set-cookie` never appear.
- `internal/stats/requestcontext.go:49-59` — `clientRequestHeaders`
  prefers `HTTP.OriginalRequest` and falls back to `HTTP.Request`; it is
  the "before" side used today for the one header map that exists.
- `internal/stats/store.go:240-...` — `request_captures` schema;
  `:359-365` `ensureColumns` for the additive columns; `:1145-1167`
  `PutCapture` upsert; `:1091` and `:1111` derive `captured` from
  `EXISTS(SELECT 1 FROM request_captures ...)`; `:1352-1376` `Cleanup`
  prunes captures by `created_at`.
- `x/recorder/recorder.go:67-98` — `HTTPRecorderObject` carries
  `Request`/`Response` plus `OriginalRequest`/`OriginalResponse`, each
  with an `http.Header` (`:37-48`).
- `x/internal/util/forwarder/sniffer_http.go:631-635` — originals are
  captured only when `hasReqRewrite`/`hasRespRewrite` hold;
  `:675-681` clones the pre-rewrite request headers.
- `internal/gateway/build.go:665` sets `RequestHeader["Accept-Encoding"]`
  unconditionally and `:701-702` sets both request and response body
  rewrites, so a request that reaches a node arrives at the recorder with
  `OriginalRequest` and `OriginalResponse` populated. This is a
  load-bearing dependency of the before/after pair, not an accident.
- Verified on 2026-12-10 against a local fake upstream:
  - a routed request with `mode: sample` stored `requestHeaders.user-agent`
    as the client's `hdr-probe/1.0`, not the upstream User-Agent injected
    by `build.go:651`, which is only possible when `OriginalRequest` is
    present;
  - `authorization` (sent as `Bearer sk-...`) and `set-cookie` (returned
    by the fake upstream) never reached the capture;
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
  allowlist; `AGENTS.md` still claims "Never capture headers", which
  `5f0384c3` already made false.

## Approaches considered

**A. Two columns on `requests`, gated by a new `capture.headers` key.**
Cheapest write path and the snapshot would follow `retainRequests`.
Rejected on the maintainer's call: it adds a second config surface when
`capture.mode` already expresses "what to record", and it splits header
diagnostics away from the capture view that already renders them.

**B. A `header` value on `capture.mode`, stored in `request_captures`.**
Chosen. Existing modes keep their meaning, `off` still creates nothing,
the console already knows how to render a capture's headers, and rules
compose: a rule still upgrades a request to full body capture.

**C. A separate `request_headers` table.** Rejected: one more table, one
more cleanup path and one more write, with nothing A or B cannot do.

## Design

### Mode semantics

| mode | body previews | header snapshots | capture rows |
| --- | --- | --- | --- |
| `off` (default) | none | none | none |
| `header` | none | every recorded request | every request with an HTTP object |
| `errors` | failures only | failures only | failures only |
| `sample` | sampled | sampled | sampled |

Rules are evaluated before the mode and are unchanged: a matching rule
always buffers bodies and keeps headers, so `mode: header` plus a rule
gives "headers everywhere, bodies on demand" in a single row. `header` is
deliberately not composable with `errors`; a rule covers the
body-on-failure case if it ever matters.

### Where the snapshot is built

Header capture does **not** go through the session lifecycle. `Start` is
only reached from the body rewriter, so building it there would leave
every unrouted request without a snapshot and would put every concurrent
request into `maxSessions`, where a burst of long SSE requests could
exhaust the session budget and starve an on-demand rule's body capture.

Instead the recorder synthesizes it. `Recorder.Record` already runs for
every recorded request and already has `ro.HTTP`:

```go
cap, ok := r.capture.Finish(req.SID)   // body capture, unchanged
if !ok && r.capture.HeadersOnly() {    // policy mode == "header"
    cap = &capture.Capture{Reason: "mode:header", CreatedAt: time.Now()}
}
```

`HeadersOnly()` reads the same policy `SetPolicy` already stores, so no
per-request state is added: `maxSessions`, `maxTotalBytes`, `Start`,
`Offer`, `Finish` and the rules-first ordering are all untouched, and a
rule and `header` mode can never produce two rows for one request.

### Header snapshots

Four maps, two directions, both sides. The existing two keep their source
and their JSON names so nothing that reads them breaks:

| JSON field | source | meaning |
| --- | --- | --- |
| `requestHeaders` | `clientRequestHeaders(&ro)` | client → cuttle (before) |
| `requestHeadersForwarded` (new) | `ro.HTTP.Request.Header` | cuttle → upstream (after) |
| `responseHeadersOriginal` (new) | `ro.HTTP.OriginalResponse.Header` | upstream → cuttle (before) |
| `responseHeaders` | `ro.HTTP.Response.Header` | cuttle → client (after) |

All four go through `captureHeaders`, so the allowlist and the redaction
rule apply to every side. The response pair is stored even though only the
request pair was asked for: the code path is identical, `OriginalResponse`
is populated whenever a node ran, and "which headers did cuttle change"
is the same question in both directions.

The allowlist gains `accept-encoding`, `accept` and `anthropic-beta`: the
first is the header behind the zstd/SSE incident recorded in project
memory, and both `accept` and `anthropic-beta` change upstream behavior
without carrying prompts or credentials. The list is shared, so this also
enriches `errors`/`sample`/rule captures and the discarded-attempt rows
(`recorder.go:87`); a separate mode-aware list would make the same request
show different headers depending on the policy and is not worth it.

### Nil and empty handling

- `ro.HTTP == nil` — the recorder saw no HTTP request at all — writes no
  snapshot; `hasCapture` stays false.
- `OriginalRequest`/`OriginalResponse` are nil-guarded; on a path that
  configured no rewrite the "before" side is simply absent.
- If all four maps come out empty, no row is written. An all-empty
  snapshot answers nothing and would only inflate `request_captures`.
- For an unrouted request the "before" and "after" request maps are both
  the inbound headers, which is correct: nothing was rewritten.

### Storage

`request_captures` gains `request_headers_forwarded`,
`response_headers_original` and `has_body`, all via `ensureColumns` and
all `NOT NULL DEFAULT ''` / `0`, so an old database opens unchanged and
old rows read as "no forwarded headers, no body".

`has_body` is set by `PutCapture` from whether any body-preview column is
non-empty. It exists so the Sessions filter does not have to test eight
text columns:

- `captured=1` now means **has body previews**, which keeps the filter
  useful in `header` mode where every row has a capture.
- `Request.hasCapture` keeps its meaning (a capture row exists) and a new
  `hasBodyCapture` carries the body answer; the console badges and
  filters on the latter.

This is a deliberate narrowing of `captured=1`. Its only consumer is the
console in this repository, and the old meaning would match every row in
the new mode.

### Retention

Capture rows keep following `capture.retain` (24h default) while their
request rows follow `retainRequests` (168h). In `header` mode a header
snapshot disappears six days before its request does. Rather than
introduce a second retirement clock, the data-plane apply path
(`internal/gateway/gateway.go:421-424`, which already sets both the policy
and the capture retention on every load and reload) warns once per apply
when `capture.retain > retainRequests`, because a snapshot outliving its
request row is unreachable; `docs/reference.md` tells an operator using
`header` mode to raise `capture.retain` to match. The two header maps
measured 200 bytes of JSON for a typical chat request (64 request, 136
response), so a header-only row is a few hundred bytes with SQLite
overhead: a week of 10k requests a day is tens of megabytes, not
gigabytes.

### Console

- Settings: the mode select gains `header` ("仅 header" / "Headers only"),
  and the section heading and helper text stop calling this feature
  "错误捕获" since `header` has nothing to do with errors.
- Sessions: the filter label becomes "仅捕获正文" and the tag becomes
  "已捕获正文"; both read `hasBodyCapture`.
- Request detail: the existing header sections become side-by-side pairs
  with a marker on values that differ between the two sides, and the
  sections stay hidden when a side is absent.

## Testing

- `internal/capture`: `HeadersOnly` follows the policy mode; rules,
  `errors`, `sample` and `off` are unchanged; no session is opened for a
  request in `header` mode (so `maxSessions` is not consumed).
- `internal/stats`: a `header`-mode routed request persists a row whose
  four header maps are populated and whose body previews are empty; an
  **unrouted** 502 gets a snapshot too; a dial failure keeps the request
  side and drops the response side; `authorization`, `cookie` and
  `set-cookie` are absent from all four maps; `has_body` distinguishes the
  two kinds of row; `captured=1` returns only body rows; a rule in
  `header` mode produces one row with both bodies and headers.
- `internal/config`: `header` validates, an unknown mode still fails, and
  the `capture.retain > retainRequests` warning fires.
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
- Whether the mode select should show a hint that `header` does not record
  bodies, and where that hint lives.
