# Structured JSON Tree for Captured Bodies — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give every captured-body preview in the request detail drawer an `原文 | 结构` toggle; the structured view renders the parsed JSON as an expandable antd `Tree` so LLM call data structures can be studied layer by layer.

**Architecture:** A pure module (`web/src/jsonTree.ts`) parses preview text (raw JSON, or SSE `data:` payloads), maps values to `DataNode[]` title strings, and computes depth-2 default expansion. The existing `Preview` component in `RequestDetail.tsx` owns the toggle state and renders either today's `<pre>` or the non-virtualised `Tree`; parse failure keeps today's rendering with no toggle.

**Tech Stack:** React 18.3.1, antd 5.22 (`Tree`, `Segmented`), TypeScript, vitest 2.1 (`renderToStaticMarkup` SSR tests + `createRoot`/`act` jsdom DOM tests).

**Spec:** `docs/superpowers/specs/2026-12-11-capture-json-tree-design.md`

## Global Constraints

- antd `^5.22.5`, React `18.3.1`, vitest `2.1.8` — no new dependencies, including no `@testing-library/react`.
- Admin UI source strings are Chinese and translated through `web/src/locales/en-US.ts`; add both sides for new text. The segmented labels are `原文` / `结构` (control text, stays text — no icon).
- Web gate, from `web/`: `npm test`, then `npx tsc --noEmit`, then `npm run build`.
- The `Tree` is NOT virtualised: no `height` prop, the container scrolls (spec: builder-check resolution).
- Node titles in `toTreeData` are strings; full string values reach the DOM only through `titleRender` + path lookup in the component, keeping `jsonTree.ts` framework-free.
- `Preview` instances are keyed per request (spec), so toggle state never leaks across requests in the in-place-swapping drawer.
- Only `StructureNode` in this plan writes `web/src/jsonTree.ts` / `jsonTree.test.ts`; only `PreviewTreeView` writes the `Preview` body — no two tasks share a file's ownership.

## Review Focus

- **A clipped body** (`maxBytes`) that is not valid JSON must render exactly as today — raw `<pre>`, truncation glyph, no toggle — because truncated previews are the common case for captured bodies.
- **An SSE preview** whose text starts with `event:` must not leak the framing into the tree; only the joined `data:` payload is parsed, and a bare `data: [DONE]` shows as a single scalar leaf.
- **The same drawer staying open across requests** (row swap without close) must not carry the previous request's `原文`/`结构` choice into the next request's body; keying by request id is the fix and a DOM test pins it.
- **A wide/deep body at depth 2** (long `messages[]`, nested tool arguments) must not explode the DOM: expansion is depth-only, strings preview at 80 chars, and the tree is non-virtualised by design — if a reviewer finds a capture that janks, the fix is a smaller depth, not virtualisation (which would break SSR rendering).
- **A JSON `null` body or leaf** must not read as "parse failed": `undefined` is the failure sentinel, `null` is a value.

---

### Task 1: JSON tree data module

**Files:**
- Create: `web/src/jsonTree.ts`
- Test: `web/src/jsonTree.test.ts`

**Interfaces:**
- Produces: `parsePreview(text: string, isSSE: boolean): unknown | undefined`, `toTreeData(value: unknown): DataNode[]`, `initialExpandedKeys(value: unknown): string[]`, and `type PreviewMode` does NOT live here (Task 2 owns it). Task 2 consumes all three functions plus the path-key scheme: root `root` (`$`), object children `$.key`, array children `$[0]` / `$.a[0]`, so a leaf's full value can be recovered by walking the parsed value with the same path.

- [ ] **Step 1: Write the failing tests**

Create `web/src/jsonTree.test.ts`:

```ts
import { describe, expect, it } from 'vitest';
import { initialExpandedKeys, parsePreview, toTreeData } from './jsonTree';
import type { DataNode } from 'antd/es/tree';

const leaves = (nodes: DataNode[]): DataNode[] =>
  nodes.flatMap((n) => (n.children ? leaves(n.children) : [n]));

describe('parsePreview', () => {
  it('parses plain JSON objects, arrays and scalars', () => {
    expect(parsePreview('{"a":1}', false)).toEqual({ a: 1 });
    expect(parsePreview('[true,null]', false)).toEqual([true, null]);
    expect(parsePreview('"hi"', false)).toBe('hi');
  });

  it('returns undefined for malformed or clipped text', () => {
    expect(parsePreview('{"a":', false)).toBeUndefined();
    expect(parsePreview('not json', false)).toBeUndefined();
  });

  it('treats JSON null as a value, not a failure', () => {
    expect(parsePreview('null', false)).toBeNull();
  });

  it('strips SSE framing and joins multi-line data', () => {
    const sse = 'event: message\ndata: {"choices":\ndata: [{"delta":{"content":"x"}}]}\n\n';
    expect(parsePreview(sse, true)).toEqual({ choices: [{ delta: { content: 'x' } }] });
  });

  it('returns the DONE sentinel as a string scalar', () => {
    expect(parsePreview('data: [DONE]\n\n', true)).toBe('[DONE]');
  });

  it('returns undefined when an SSE event carries no data lines', () => {
    expect(parsePreview('event: ping\n\n', true)).toBeUndefined();
  });
});

describe('toTreeData', () => {
  it('titles the root and counts object children', () => {
    const [root] = toTreeData({ a: 1, b: 2 });
    expect(root.key).toBe('root');
    expect(root.title).toBe('$');
    expect(root.children).toHaveLength(2);
  });

  it('titles arrays with their length and objects with their child count', () => {
    const titles = leaves(toTreeData({ list: [1, 2, 3], obj: { x: 1 } })).map((n) => n.title);
    expect(titles).toContain('list: [3]');
    expect(titles).toContain('obj: {1}');
  });

  it('suffixes scalars with their type', () => {
    const titles = leaves(toTreeData({ s: 'v', n: 42, b: true, z: null })).map((n) => n.title);
    expect(titles).toContain('s: "v" (string)');
    expect(titles).toContain('n: 42 (number)');
    expect(titles).toContain('b: true (boolean)');
    expect(titles).toContain('z: null (null)');
  });

  it('previews long strings at 80 chars with an ellipsis', () => {
    const long = 'x'.repeat(120);
    const [leaf] = leaves(toTreeData({ s: long }));
    expect(String(leaf.title)).toContain(`${'x'.repeat(80)}…`);
    expect(String(leaf.title)).not.toContain('x'.repeat(81));
  });

  it('renders empty containers as unexpandable leaves', () => {
    const nodes = leaves(toTreeData({ o: {}, a: [] }));
    expect(nodes.map((n) => n.title)).toEqual(['o: {} (0)', 'a: [] (0)']);
    expect(nodes.every((n) => !n.children)).toBe(true);
  });

  it('keys nested nodes by full path', () => {
    const [root] = toTreeData({ a: [{ b: 1 }] });
    const item = root.children?.[0].children?.[0] as DataNode;
    expect(item.key).toBe('$.a[0]');
    expect(item.children?.[0].key).toBe('$.a[0].b');
  });
});

describe('initialExpandedKeys', () => {
  it('expands only the root and its children (depth down to 2)', () => {
    const keys = initialExpandedKeys({ a: { b: { c: 1 } }, list: [{ x: 1 }] });
    expect(keys).toContain('root');
    expect(keys).toContain('$.a');
    expect(keys).toContain('$.list');
    expect(keys).not.toContain('$.a.b');
    expect(keys).not.toContain('$.list[0]');
  });

  it('expands a scalar root alone', () => {
    expect(initialExpandedKeys('hi')).toEqual(['root']);
    expect(initialExpandedKeys({})).toEqual(['root']);
  });
});
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && npx vitest run src/jsonTree.test.ts`
Expected: FAIL — module `./jsonTree` does not exist.

- [ ] **Step 3: Implement `web/src/jsonTree.ts`**

Export `parsePreview`, `toTreeData`, `initialExpandedKeys` with the signatures above. Rules (spec-verbatim):

- `parsePreview`: non-SSE is `JSON.parse(text)` in try/catch → `undefined` on throw. SSE: split on `\n`; drop lines that are empty or start with `event:`, `id:`, `retry:`; collect lines starting with `data:`, strip the prefix and one optional leading space; join with `\n`; if the joined payload trimmed is `[DONE]`, return the string `'[DONE]'`; else `JSON.parse`, `undefined` on throw. No `data:` lines at all → `undefined`. A parsed `null` is returned as `null`, never the sentinel.
- `toTreeData`: root node `{ key: 'root', title: '$', children }` wrapping the value (scalar root → a single leaf child titled after the root's own key/value per the scalar rules, or the root itself as a leaf — pick the simpler consistent shape and keep the tests above passing: for a scalar root the test only asserts `initialExpandedKeys` and leaf titles through `leaves()`, so either shape works as long as `leaves(toTreeData('hi'))` yields one leaf). Child key = parent path + `.name` for objects, parent path + `[i]` for arrays, root path `$`. Titles: object branch `name: {n}`, array branch `name: [n]`, empty object `name: {} (0)`, empty array `name: [] (0)` (leaves, no `children`); string leaf `name: "preview" (string)` where preview is the value's first 80 chars, escaped for display (`\` → `\\`, `"` → `\"`, newline → `\n`), plus `…` appended after the escaped preview (still inside the quotes) iff `value.length > 80` — the truncation test asserts exactly 80 x's followed by `…` and no 81st x, so do not slice a `JSON.stringify` result; number/boolean `name: value (number|boolean)`; null `name: null (null)`.
- `initialExpandedKeys`: `['root']` plus every child key at depth 1 from root (spec: "depth ≤ 2" counting root as depth 0 — the test above pins exactly this: root, `$.a`, `$.list` expanded; `$.a.b` and `$.list[0]` not).

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web && npx vitest run src/jsonTree.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/jsonTree.ts web/src/jsonTree.test.ts
git commit -m "feat(web): add pure JSON tree data for captured bodies"
```

---

### Task 2: Preview toggle + tree view

**Files:**
- Modify: `web/src/components/RequestDetail.tsx` (`Preview` component, lines 15–41; the eight call sites at lines 314–327; antd import line 3)
- Modify: `web/src/locales/en-US.ts`
- Test: `web/src/components/RequestDetail.test.tsx`, `web/src/components/RequestDetail.dom.test.tsx`

**Interfaces:**
- Consumes: `parsePreview`, `toTreeData`, `initialExpandedKeys` from Task 1.
- Produces: `Preview` gains an optional `isSSE?: boolean` prop; `PreviewMode` type local to the file (`'raw' | 'tree'`), default `'tree'` when the text parses. `RequestDetail` keys each `Preview` by `${request.requestId}:${label}`.

- [ ] **Step 1: Add the locale strings**

In `web/src/locales/en-US.ts` add (`原文`/`结构` don't exist yet):

```ts
'原文': 'Raw',
'结构': 'Structured',
```

- [ ] **Step 2: Write the failing SSR tests**

Append to `web/src/components/RequestDetail.test.tsx` (file already sets `setActiveLang('zh-CN')` at the top):

```tsx
describe('RequestDetail structured previews', () => {
  const withBody = (text: string) =>
    renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:errors',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestOriginal: text,
          },
        }}
      />,
    );

  it('shows the raw/structured toggle on a parseable preview', () => {
    const html = withBody('{"model":"m1","max_tokens":64}');
    expect(html).toContain('原文');
    expect(html).toContain('结构');
  });

  it('renders the tree by default with keys and scalar values', () => {
    const html = withBody('{"model":"m1","max_tokens":64}');
    expect(html).toContain('model');
    expect(html).toContain('m1');
    expect(html).toContain('max_tokens');
  });

  it('falls back to raw text with no toggle when the body does not parse', () => {
    const html = withBody('{"model":"m1","max_to');
    expect(html).toContain('{"model":"m1","max_to');
    expect(html).not.toContain('结构');
  });

  it('parses SSE payloads instead of showing the framing', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:errors',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 1,
            sseFirstOriginal: 'event: message\ndata: {"id":"chatcmpl-1","object":"chat.completion.chunk"}\n\n',
          },
        }}
      />,
    );
    expect(html).toContain('chatcmpl-1');
    expect(html).not.toContain('data: {');
  });
});
```

Note: the SSR test file imports `RequestDetail` only; `base` is already defined there. The `base` capture in existing tests has no previews, so existing assertions are unaffected.

- [ ] **Step 3: Write the failing DOM toggle test**

Create `web/src/components/RequestDetail.dom.test.tsx`, following the `IconAction.dom.test.tsx` pattern (`// @vitest-environment jsdom`, `createRoot`, `act`):

```tsx
// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { RequestDetail } from './RequestDetail';
import type { RequestRow } from '../api/types';

const row = (id: string, body: string): RequestRow =>
  ({
    requestId: id,
    sid: id,
    ts: '2026-11-06T00:00:00Z',
    model: 'm',
    provider: 'p',
    status: 200,
    durationMs: 1,
    inputTokens: 1,
    outputTokens: 1,
    capture: {
      reason: 'mode:errors',
      createdAt: '2026-11-06T00:00:00Z',
      sseEvents: 0,
      requestOriginal: body,
    },
  }) as RequestRow;

const segment = (root: HTMLElement, label: string) =>
  Array.from(root.querySelectorAll<HTMLElement>('.ant-segmented-item'))
    .find((el) => el.textContent?.trim() === label);

afterEach(() => {
  document.body.innerHTML = '';
});

describe('RequestDetail preview toggle', () => {
  it('switches between the tree and the raw text', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', '{"model":"m1"}')} />);
    });

    // Default: structured. The raw one-line JSON is not shown as text.
    expect(host.textContent).toContain('model');

    await act(async () => {
      segment(host, '原文')?.click();
    });
    expect(host.textContent).toContain('{"model":"m1"}');

    await act(async () => {
      segment(host, '结构')?.click();
    });
    expect(host.textContent).toContain('model');

    await act(async () => {
      root.unmount();
    });
  });

  it('resets the mode when the drawer swaps to another request', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', '{"model":"m1"}')} />);
    });
    await act(async () => {
      segment(host, '原文')?.click();
    });
    expect(host.textContent).toContain('{"model":"m1"}');

    // Same drawer, new request: back to the structured default.
    await act(async () => {
      root.render(<RequestDetail request={row('r2', '{"model":"m2"}')} />);
    });
    expect(host.textContent).toContain('m2');
    expect(host.textContent).not.toContain('{"model":"m2"}');

    await act(async () => {
      root.unmount();
    });
  });
});
```

The reset test pins the spec'd keying (`key` by request id + label in `RequestDetail`); without the key, the second render keeps `原文` mode and the assertion fails.

- [ ] **Step 4: Run the new tests to verify they fail**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx src/components/RequestDetail.dom.test.tsx`
Expected: FAIL — no `原文`/`结构` toggle, the fallback test's `not.toContain('结构')` already passes trivially but the tree assertions fail.

- [ ] **Step 5: Rework `Preview` in `RequestDetail.tsx`**

Replace the `Preview` component (lines 15–41) with a toggle-owning version:

- Signature: `Preview({ label, text, truncated, isSSE }: { label: string; text?: string; truncated?: boolean; isSSE?: boolean })`.
- Parse once per render: `const parsed = text ? parsePreview(text, !!isSSE) : undefined;` — `undefined` (and `text` empty) keeps today's exact behaviour: empty text → render nothing; unparseable → raw `<pre>` only, no toggle.
- Local state `const [mode, setMode] = useState<PreviewMode>('tree')`. When `parsed === undefined`, ignore `mode` and always render raw.
- Heading `Space` becomes: label `Typography.Text strong`, `TruncatedHint` when `truncated`, and — only when parseable — `<Segmented size="small" value={mode} onChange={(v) => setMode(v as PreviewMode)} options={[{ value: 'raw', label: t('原文') }, { value: 'tree', label: t('结构') }]} />`.
- Raw body: today's `<pre>` verbatim (same styles).
- Structured body: same themed box as the `<pre>` (`background: var(--gw-surface)`, border, radius, `maxHeight: 220`, `overflow: auto`) containing:

```tsx
<Tree
  showLine={false}
  treeData={toTreeData(parsed)}
  defaultExpandedKeys={initialExpandedKeys(parsed)}
  titleRender={(node) => leafTitle(node, parsed)}
/>
```

where `leafTitle` wraps a string leaf's title in `<span title={fullString}>` — recovering the full value by walking `parsed` with the node's path key (`$.a[0].b`; root `$`). Only apply the span when the walk lands on a string longer than the 80-char preview the title shows; otherwise return `node.title` unchanged. (`titleRender` receives `DataNode`; the path key is on `node.key`.)

- [ ] **Step 6: Wire the call sites**

- Add `isSSE` to the four SSE `Preview` calls (首/末事件 × 原始/改写后).
- Key every `Preview` in `RequestDetail` by `` `${request.requestId}:${label}` `` so mode state resets per request (spec). The labels are already distinct strings (`原始请求`, …), so the key is stable across re-renders of the same request.

- [ ] **Step 7: Run the new tests to verify they pass**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx src/components/RequestDetail.dom.test.tsx src/jsonTree.test.ts`
Expected: PASS all three files. If the SSR tree assertions fail because antd `Tree` does not emit expanded children under `renderToStaticMarkup`, fall back per spec: keep `toTreeData`/`initialExpandedKeys` assertions (Task 1) and assert the toggle + raw fallback in SSR, leaving tree-content assertions to the DOM test — but try the markup assertions first, since `defaultExpandedKeys` mounts expanded subtrees server-side.

- [ ] **Step 8: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass (571 existing + new tests).

- [ ] **Step 9: Commit**

```bash
git add web/src/components/RequestDetail.tsx web/src/components/RequestDetail.test.tsx web/src/components/RequestDetail.dom.test.tsx web/src/locales/en-US.ts
git commit -m "feat(web): add raw/structured toggle with JSON tree for captured bodies"
```

---

### Task 3: Whole-branch verification

**Files:** none modified (implementation records go in this plan's Task 3 record; see Implementation record section below).

- [ ] **Step 1: Run the full gate**

```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```

Expected: all pass. The Go side is untouched, but `npm run build` regenerates `internal/admin/dist`, so the Go build must run after it (repo rule).

- [ ] **Step 2: Check the drawer by eye**

Open the Sessions page, open a request with a capture, and confirm: each parseable preview shows `原文 | 结构` defaulting to the tree with the first two layers expanded; expanding a node reveals the next layer; switching to `原文` shows the one-line JSON; a clipped (truncated) preview shows only raw text; an SSE preview shows the payload tree without `data:` framing; switching to another request resets every toggle to `结构`.

## Implementation record

(Filled in per task as each completes: date/status, repo + commit SHA, files changed, tests/commands and results, review findings and fixes, deferred items.)

### Task 1 record
- Date/status: 2026-12-11; done.
- Repository + commit SHA: cuttle `9663a217` — `feat(web): add pure JSON tree data for captured bodies`. This record follows in a docs commit (see that commit's parent).
- Files changed: `web/src/jsonTree.ts` (new: `parsePreview` with SSE framing strip and `[DONE]` sentinel, `toTreeData` with `root`/`$` synthetic root and full-path child keys, `initialExpandedKeys` root + depth-1 children), `web/src/jsonTree.test.ts` (new, brief tests).
- Tests/commands: RED first (`npx vitest run src/jsonTree.test.ts` → module missing); then GREEN 14/14; `npx tsc --noEmit` clean.
- Review findings and fixes: none (no review run yet; controller dispatches separately).
- Deferred items/limitations:
  - Brief deviation (test only): the branch-title test asserted `list: [3]` / `obj: {1}` through `leaves()`, which recurses past branch nodes, so it cannot pass against any titled-branch implementation; the test now walks all nodes via an added `allNodes` helper, assertions unchanged. All other brief tests verbatim.
  - Scalar/empty-container root: `toTreeData` returns the root itself as a single leaf keyed `root` (titled `$: …`); `initialExpandedKeys` still returns `['root', ...]` per the brief test.

### Task 2 record
- Date/status: 2026-12-11; done.
- Repository + commit SHA: cuttle `c2fc3998` — `feat(web): add raw/structured toggle with JSON tree for captured bodies`. This record follows in a docs commit (see that commit's parent).
- Files changed: `web/src/components/RequestDetail.tsx` (`Preview` gains `isSSE`, local `PreviewMode` state defaulting to `tree` when parseable, optional small `Segmented` `原文`/`结构` in the heading, today's raw `<pre>` verbatim as the fallback/`原文` body, antd `Tree` (non-virtualised, `blockNode`, `showLine={false}`) in the same themed box for `结构`, `titleRender` tooltip wrapping truncated string leaves; eight call sites keyed `${request.requestId}:${label}` with `isSSE` on the four SSE previews), `web/src/locales/en-US.ts` (`原文`→Raw, `结构`→Structured), `web/src/components/RequestDetail.test.tsx` (brief SSR tests + two tooltip tests), `web/src/components/RequestDetail.dom.test.tsx` (new: toggle switch + per-request mode reset), `web/src/jsonTree.ts`/`jsonTree.test.ts` (escaped path-key scheme + `lookupPathValue`, see below).
- Tests/commands: RED first (new SSR/DOM/jsonTree tests failed: no toggle, no tree, no `lookupPathValue`; 10 failures across the three files); then GREEN: focused `npx vitest run src/components/RequestDetail.test.tsx src/components/RequestDetail.dom.test.tsx src/jsonTree.test.ts` → 55/55; full web gate `npm test` → 598/598 (59 files), `npx tsc --noEmit` clean, `npm run build` OK.
- Review findings and fixes: none yet (review dispatched separately). Self-review before commit: SSR markup assertions pass as the spec hoped (antd `Tree` emits expanded subtrees under `renderToStaticMarkup`); `React` namespace type used for the `titleRender` return because antd's `DataNode.title` widens to a function form.
- Deferred items/limitations:
  - Path-key decision (Task 1 reviewer note): implemented the escaped-key scheme rather than documenting the collision — `jsonTree.ts` now escapes `.`/`[`/`]`/`\` in object keys (`{"a.b":1}` → `$.a\.b`, distinct from nested `$.a.b`) in both `toTreeData` and `initialExpandedKeys`, and exports `lookupPathValue` which `titleRender` uses to recover the full string for the tooltip; `jsonTree.test.ts` pins the escaping and the lookup, and a RequestDetail SSR test pins that a dotted-key long string does not leak its tooltip onto the nested leaf.
  - Brief deviation (test only): the unparseable-fallback SSR assertion expected the literal `{"model":"m1","max_to` in the markup; `renderToStaticMarkup` escapes quotes to `&quot;`, so the assertion now checks the escaped form.
  - Brief deviation (DOM test setup only): the brief's DOM test had no `setActiveLang`/`matchMedia`/`IS_REACT_ACT_ENVIRONMENT` setup; labels are Chinese only under `zh-CN`, so the test pins the language and stubs `matchMedia` like the other `*.dom.test.tsx` files.
  - `blockNode` chosen for the `Tree` (spec left it open) so title rows take the full row width; `height` stays unset (not virtualised).
  - Flipping `结构 → 原文 → 结构` remounts the `Tree` and loses manual expansions (accepted by spec).

### Task 3 record
- Date/status: 2026-12-12; complete.
- Repository + commit SHAs: cuttle feature `9663a217` (Task 1, `feat(web): add pure JSON tree data for captured bodies`) and `c2fc3998` (Task 2, `feat(web): add raw/structured toggle with JSON tree for captured bodies`); final-review fix wave `28ef595c` (`fix(web): stabilize preview keys and dedup preview length`). This record follows in a docs commit (see that commit's parent).
- Files changed: fix wave — `web/src/jsonTree.ts` (`STRING_PREVIEW_LENGTH` now exported as the single source), `web/src/components/RequestDetail.tsx` (imports the shared constant, local copy deleted; the eight `Preview` keys now use language-independent capture field names — `requestOriginal`, `requestRewritten`, `responseOriginal`, `responseRewritten`, `sseFirstOriginal`, `sseFirstRewritten`, `sseLastOriginal`, `sseLastRewritten` — instead of the translated labels, with `label={t(...)}` unchanged), `web/src/components/RequestDetail.dom.test.tsx` (switch-back now asserts the raw JSON is gone after clicking `结构`). Feature files are listed in the Task 1 and Task 2 records above.
- Tests/commands: controller-verified pre-fix gate — web 598/598 tests, `tsc` clean, build OK; Go build/vet/`test ./... -count=1` all pass. Re-run after the fix wave: focused `npx vitest run src/components/RequestDetail.test.tsx src/components/RequestDetail.dom.test.tsx src/jsonTree.test.ts` → 55/55; full web gate `npm test` → 598/598 (59 files), `npx tsc --noEmit` clean, `npm run build` OK.
- Review findings and fixes: Task 1 Approved; Task 2 Approved; final whole-branch review SHIP-WITH-FIXES with 3 minors, all fixed in `28ef595c` (dedup `STRING_PREVIEW_LENGTH`, language-independent Preview keys, strengthened DOM switch-back assertion). Review item (c) verified closed; items (a) and (b) also deferred (see below).
- Deferred items/limitations:
  - Task 3 Step 2 eye-check NOT done — no browser run was made, so the drawer behaviour is verified only by TypeScript, Vitest (SSR + jsdom DOM) and the production build, not by visual inspection. The checklist (default `结构` with two layers expanded, `原文` swap, clipped-preview raw-only, SSE framing-free tree, per-request reset) remains to be confirmed by eye.
  - Review items (a) and (b) deferred by the final review; item (c) verified closed.
