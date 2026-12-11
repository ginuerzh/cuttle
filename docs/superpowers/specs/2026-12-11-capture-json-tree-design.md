# Design: structured (JSON tree) view for captured bodies in the request detail drawer

## Intent

The detail drawer's `捕获详情` section renders every captured body preview
as a flat `<pre>` block of raw text: `原始请求`, `改写后请求`, `原始响应`,
`改写后响应`, and the four SSE first/last event previews. Reading an LLM
call's data structure out of a one-line JSON blob is painful — the message
list, tool calls and arguments are all there, but nothing is navigable.

The user wants to study the data structure of LLM calls by expanding it
layer by layer, like a DevTools JSON viewer. Each preview gains an
`原文 | 结构` toggle: `原文` is today's raw text block, `结构` is a
collapsible tree over the parsed JSON.

## Goals

- Every preview block shows a per-block `原文 / 结构` segmented toggle
  (default `结构`, see below) in its heading row, next to the label and
  the existing `TruncatedHint` glyph.
- The structured view renders the parsed body as an antd `Tree`:
  - object node: key, `{n}` child count;
  - array node: index, `[n]` length;
  - scalar leaf: key, value preview, and a type suffix
    (`string`, `number`, `boolean`, `null`).
  - String values are previewed truncated to ~80 chars with an ellipsis
    and a `title` tooltip carrying the full value.
  (builder-check resolution: virtualisation is deliberately OFF — no
  `height` prop, the container scrolls; the worst case is bounded by
  `maxBytes` (default 1 MiB) and depth-2 expansion, and SSR must keep
  rendering expanded subtrees for the markup assertions below.)
- Nodes expand level by level through the tree's own switcher; the
  initial expanded set is computed from the parsed data (depth ≤ 2).
- A preview whose text does not parse as JSON (including bodies clipped
  by `maxBytes`, plain-text bodies, and SSE framings) falls back to
  `原文` automatically — no toggle, no error, today's exact rendering.
- SSE previews: the stored text is one SSE event (the first or last
  event, framing included). The structured view strips the `data:`
  framing — lines starting with `data:` joined by newline, `event:` /
  `id:` lines ignored, a bare `[DONE]` handled as a scalar — and parses
  the payload; if that fails, fall back to `原文`.
- No new dependency. antd `^5.22.5` is already in use; `Tree` and
  `Segmented` come from it.

## Non-goals / anti-goals

- No backend, API, capture or storage change. Parsing happens in the
  browser.
- No semantic summarisation (no special-casing `messages[]`, tool calls,
  `choices[]`, etc.). The tree is the JSON, nothing more.
- No diffing between `原始` and `改写后` — that is the header panel's
  job and out of scope here.
- No search, no copy-path, no syntax highlighting of the raw view.
  Those are follow-ups if the tree proves useful; they do not block.
- Not a JSON viewer library (see approaches).

## Constraints and current behavior

- `Preview` in `web/src/components/RequestDetail.tsx` (lines 15–41) is a
  local component taking `label`, `text`, `truncated`. Call sites are
  the eight previews in `RequestDetail` (request/response ×
  original/rewritten, SSE first/last × original/rewritten). It renders
  nothing when `text` is empty.
- Preview text comes from `internal/capture`: request bodies are
  `appendPreview`-accumulated raw bytes; SSE first/last events are a
  single event's raw text (`clip`ed to `maxBytes`), so SSE text
  typically starts with `event: …\ndata: …`.
- `Preview`'s current container: `<pre>` with `maxHeight: 220`,
  `overflow: auto`, `whiteSpace: pre-wrap`, `wordBreak: break-all`,
  themed background/border/radius, `fontSize: 12`.
- Web i18n: source strings are Chinese, keyed in
  `web/src/locales/en-US.ts` via `translate as t`. Icon-only /
  glyph-only rule from the header-display pass: a hint carrying one
  meaning prefers an icon; the segmented labels `原文` / `结构` are
  control text (data-adjacent), so they stay text like form footers.
- i18n keys `原文` (raw) and `结构` (structured) do not exist yet and
  must be added to both locales.
- Tests today are `renderToStaticMarkup` SSR assertions plus jsdom DOM
  tests using `createRoot` + `act` (`*.dom.test.tsx`, e.g.
  `IconAction.dom.test.tsx`); no `@testing-library` is installed and
  none is added. antd `Tree` renders expanded subtrees server-side
  (with `defaultExpandedKeys`), which keeps the SSR assertions viable,
  and the toggle switch is covered by a jsdom DOM test using the
  existing `createRoot`/`act` pattern (see Testing).

## Approaches considered

1. **antd `Tree` + per-block toggle (chosen).** Parse in the browser,
   map the value to `DataNode`s, render `Tree` with the toggle in the
   `Preview` heading. Zero new dependencies, consistent with the
   existing antd usage, `Tree` brings expand/collapse and keyboard
   support. Virtualisation is not used (see Goals).
2. **JSON viewer library** (`@uiw/react-json-view` and peers). Prettier
   out of the box, but one more dependency to track against antd/React
   upgrades, its own theming to reconcile with the `--gw-*` variables,
   and the user picked option 1 anyway.
3. **Hand-rolled recursive inspector.** Full control over node
   rendering (type badges, copy-path), but the most code and the most
   edge cases (very deep nesting, very wide arrays) to own.

## Design

### New module: `web/src/jsonTree.ts`

Pure, framework-free functions so the logic is unit-testable without a
DOM:

- `parsePreview(text, isSSE): unknown | undefined`
  - Non-SSE: `JSON.parse(text)`; on throw return `undefined`.
  - SSE: split into lines; drop `event:`/`id:`/`retry:` lines and empty
    lines; collect lines starting with `data:` (strip the prefix and
    one optional leading space), joined with `\n`. If the payload is
    `[DONE]`, return it as the string `"[DONE]"`. Then `JSON.parse`;
    on throw return `undefined`.
  - Returns `undefined` only on failure; JSON `null` is a valid value.
- `toTreeData(value: unknown): DataNode[]`
  - Node titles are strings (`DataNode.title` is the display content,
    there is no separate title-attribute field). The full string value
    of a leaf is recovered in the component via `titleRender` + a path
    lookup into the parsed value (see Preview changes), so this module
    stays framework-free.
  - Root call wraps the value in a single synthetic node keyed
    `root` whose title is `$`.
  - Object → title `key: {n}` (n = child count), children keyed by
    path (`$.a.b`, array index `$.a[0]`).
  - Array → title `key: [n]`, children by index.
  - String → leaf title `key: "preview…" (string)`; preview = first 80
    chars. Escaping quotes/newlines for display only; the full raw
    value rides on the node's `title` tooltip (via `titleRender`, see
    below).
  - Number/boolean → `key: value (number|boolean)`.
  - `null` → `key: null (null)`.
  - Empty object/array → leaf title `key: {} (0)` / `key: [] (0)` with
    no children (not expandable).
- `initialExpandedKeys(value: unknown): string[]` — path keys of nodes
  at depth ≤ 2 (root and its children), so the first two layers are
  open on mount. Expansion is by depth only; widths are handled by the
  container's scroll, not by virtualisation.

`Preview` needs to know whether it is an SSE preview: add an optional
`isSSE` prop, set by the four SSE call sites.

### `Preview` component changes

- Heading row becomes `label` + `TruncatedHint` + (when the text parses)
  a small `Segmented` with options `原文` / `结构`.
- Default mode when the text parses:
  - SSE previews default to `结构` (the payload is the point).
  - Request/response previews default to `结构` as well.
  - A non-parsing preview shows no toggle and renders `原文` exactly as
    today.
- State is per-`Preview` (one `useState`); the two modes are mutually
  exclusive — only one body is mounted, so a drawer never mounts 16
  heavy trees.
- The `Preview` instances are keyed by the request id plus the preview
  label, and the mode state resets per request. (The drawer swaps the
  detail row in place without closing — `destroyOnClose` fires only on
  close — so an unkeyed `Preview` would leak its mode onto the next
  request's different body.) Flipping `结构 → 原文 → 结构` remounts
  the `Tree` and loses manual expansions; that is accepted, expanding
  is cheap and the default depth-2 state comes back.
- `结构` body: a bordered, themed container matching the current
  `<pre>` box (`background: var(--gw-surface)`, border, radius,
  `maxHeight: 220`, `overflow: auto`) holding an antd `Tree`
  (`showLine` off, `defaultExpandedKeys` from `initialExpandedKeys`,
  `height` unset — not virtualised, the container scrolls). Node
  titles are `Typography.Text code` (single line, ellipsis on overflow
  via the container's horizontal scroll, not `break-all`).
- Leaf string tooltips: `Tree`'s `titleRender` wraps each node title in
  a span whose `title` is the full string value, recovered by looking
  up the node's path key in the parsed value (the path-key scheme
  above doubles as the lookup path). Only string leaves whose preview
  was actually truncated get the tooltip; non-string leaves and
  untruncated strings render plain.
- `原文` body: today's `<pre>` unchanged, byte for byte.
- The toggle is part of the heading `Space`, so `TruncatedHint` and the
  existing SSR assertion (exactly one `aria-label="Truncated"` badge)
  keep working.

### Locale strings

Add to `web/src/locales/en-US.ts` (Chinese source strings are the keys):

- `原文` → `Raw`
- `结构` → `Structured`

### Unchanged paths

- Empty `text` still renders nothing.
- Non-parsing text renders the raw `<pre>` with no toggle (today's
  behaviour, including the truncation glyph).
- No other component changes. `RequestDetail`'s descriptions, attempts
  and header panels are untouched.

## Testing

Follow the existing split (SSR assertions + pure-function tests + one
jsdom DOM test for the toggle, using the `createRoot`/`act` pattern of
`IconAction.dom.test.tsx`):

- `web/src/jsonTree.test.ts` (pure):
  - `parsePreview`: plain JSON object/array/scalar; malformed JSON →
    `undefined`; SSE framing (`event:` + multi-line `data:`) → joined
    payload parsed; `data: [DONE]` → `"[DONE]"`; SSE with no `data:`
    lines → `undefined`; JSON `null` parses (not a failure sentinel).
  - `toTreeData`: object/array child counts, scalar type suffixes,
    string preview truncation at 80 chars with `…`, empty object/array
    are leaves, nested keys carry full paths.
  - `initialExpandedKeys`: depth ≤ 2 only; empty container → root only.
- `RequestDetail.test.tsx` additions:
  - a parseable request preview carries the `原文`/`结构` toggle;
  - the default renders the structured tree, with a known key and a
    scalar value visible in the SSR markup;
  - an unparseable (e.g. clipped) preview shows the raw text and no
    toggle;
  - an SSE preview renders the parsed payload's key, not the `data:`
    framing.
- DOM test (`RequestDetail.dom.test.tsx`): render `RequestDetail` in
  jsdom, click the `原文` segment, and assert the raw `<pre>` body
  (with the sample JSON text) replaces the tree; click back to `结构`
  and assert the tree keys return. This covers the interaction SSR
  cannot observe; no new test dependency.
- Gates: `cd web && npm test && npx tsc --noEmit && npm run build`,
  then the Go gate is untouched (web-only change) — but per repo rules
  the full Go gate also runs before claiming completion if the bundle
  changed (it does change: `internal/admin/dist` rebuild).

## Left to the builder

- Exact node-title typography (mono `code` vs plain text) — pick what
  reads best at 12px in the drawer; keep leaf and branch titles
  visually consistent.
- Whether `Tree` gets `blockNode`; either is fine, note the choice.
- The 80-char string preview and depth-2 defaults are starting points;
  adjust if the first real captures read badly, and say so in the
  commit message.
- Naming of the module/functions beyond the contract above
  (`jsonTree.ts`, `parsePreview`, `toTreeData`,
  `initialExpandedKeys`).
