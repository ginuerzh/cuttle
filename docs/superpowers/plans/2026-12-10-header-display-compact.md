# Compact Header Display Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the four-column before/after header table with a single value column that grows a second, orange line only on rows that changed, fold both directions into collapsed panels, and turn the `已截断` text tag into a locale-stable icon badge.

**Architecture:** Three independent slices. `HintBadge` is a new shared component (glyph + tooltip + `aria-label`) plus a `TruncatedHint` preset. `HeaderDirection` loses its comparison columns and renders name/value rows, stacking the two sides only when they differ. `RequestDetail` wraps both directions in an antd `Collapse` that mounts nothing until opened.

**Tech Stack:** React 18.3.1, antd 5.22, `@ant-design/icons` 5.5, TypeScript, vitest 2.1 with `renderToStaticMarkup`.

**Spec:** `docs/superpowers/specs/2026-12-10-header-display-compact-design.md`

## Global Constraints

- antd `^5.22.5`, React `18.3.1`, vitest `2.1.8`, `@ant-design/icons ^5.5.2` — no new dependencies.
- Tests render with `renderToStaticMarkup` from `react-dom/server` and set the language with `setActiveLang` from `web/src/i18n`.
- Admin UI source strings are Chinese and translated through `web/src/locales/en-US.ts`; add both sides for new text.
- Status hints are icons; tags that carry data (api name, count, model id, entity kind) stay text. Recorded in `AGENTS.md`.
- The detail drawer is `560` px on desktop and `100%` on mobile, so header values must keep `wordBreak: 'break-all'`.
- Web gate, run from `web/`: `npm test`, then `npx tsc --noEmit`, then `npm run build`.
- Markup facts pinned by a probe: `Typography.Text code` renders `<span class="ant-typography …"><code>…</code></span>`, and an inline `color` lands on that span's `style` attribute, so tests can assert `color:var(--gw-warning)`.

## Review Focus

- **A header whose value is the empty string** on one side must count as present and render a blank value, not the `—` placeholder. Guard on `undefined`, never on falsiness.
- **A capture with both maps empty** must render no panel at all, not an empty one with a `(0)` title.
- **Locale switched to `en-US`** must leave no `已截断` text anywhere; only `aria-label="Truncated"` may carry the meaning.
- **`truncatedFields` naming a different field** (for example `requestOriginal`) must not raise the truncation badge.
- **Keys differing only in case** (`Accept` and `accept`) must stay two distinct rows, because the maps are plain records.

---

### Task 1: HintBadge and the truncation conversions

**Files:**
- Create: `web/src/components/HintBadge.tsx`
- Test: `web/src/components/HintBadge.test.tsx`
- Modify: `web/src/styles.css:1-45` (both theme blocks)
- Modify: `web/src/pages/Requests.tsx:389`
- Modify: `web/src/components/RequestDetail.tsx:12-38` and `:219-223`

**Interfaces:**
- Consumes: `translate as t` from `web/src/i18n`.
- Produces: `HintBadge({ label, icon }: { label: string; icon: ReactNode })` and `TruncatedHint()`, both named exports of `web/src/components/HintBadge.tsx`. Tasks 2 and 3 import `TruncatedHint`.

- [ ] **Step 1: Add the warning token to both themes**

In `web/src/styles.css`, add `--gw-warning: #d97706;` to the `:root` block and `--gw-warning: #fbbf24;` to the `[data-theme='dark']` block, beside the other `--gw-*` colours.

- [ ] **Step 2: Write the failing test**

Create `web/src/components/HintBadge.test.tsx`:

```tsx
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import { setActiveLang } from '../i18n';
import { HintBadge, TruncatedHint } from './HintBadge';

// The module-level default language follows the browser, which is English under
// vitest. Pin it, or the first test sees `aria-label="Truncated"`.
setActiveLang('zh-CN');

afterEach(() => setActiveLang('zh-CN'));

describe('HintBadge', () => {
  it('leaves the localized label in the markup exactly once, never as text', () => {
    const html = renderToStaticMarkup(<TruncatedHint />);
    expect(html).toContain('aria-label="已截断"');
    expect(html.split('已截断').length - 1).toBe(1);
  });

  it('translates the accessible label with the active language', () => {
    setActiveLang('en-US');
    const html = renderToStaticMarkup(<TruncatedHint />);
    expect(html).toContain('aria-label="Truncated"');
    expect(html).not.toContain('已截断');
  });

  it('paints the glyph with the warning token', () => {
    expect(renderToStaticMarkup(<TruncatedHint />)).toContain('color:var(--gw-warning)');
  });

  it('takes any label and glyph', () => {
    const html = renderToStaticMarkup(<HintBadge label="旧数据" icon={<span>x</span>} />);
    expect(html).toContain('aria-label="旧数据"');
    expect(html).toContain('>x<');
  });
});
```

- [ ] **Step 3: Run the test to verify it fails**

Run: `cd web && npx vitest run src/components/HintBadge.test.tsx`
Expected: FAIL — `Failed to resolve import "./HintBadge"`.

- [ ] **Step 4: Implement `HintBadge`**

Create `web/src/components/HintBadge.tsx`. The tooltip carries the label; `role="img"` plus `aria-label` is what makes the meaning survive for screen readers and for `renderToStaticMarkup`, where antd does not emit a `title` attribute. The wrapper `span` is required because `Tooltip` needs a single element child.

```tsx
import { Tooltip } from 'antd';
import { ScissorOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';
import { translate as t } from '../i18n';

/** A single-meaning status hint drawn as a glyph, so its width never depends on the locale. */
export function HintBadge({ label, icon }: { label: string; icon: ReactNode }) {
  return (
    <Tooltip title={label}>
      <span
        role="img"
        aria-label={label}
        style={{ display: 'inline-flex', alignItems: 'center', color: 'var(--gw-warning)' }}
      >
        {icon}
      </span>
    </Tooltip>
  );
}

/** The `已截断` hint; the glyph is shared so every call site looks the same. */
export function TruncatedHint() {
  return <HintBadge label={t('已截断')} icon={<ScissorOutlined />} />;
}
```

- [ ] **Step 5: Run the test to verify it passes**

Run: `cd web && npx vitest run src/components/HintBadge.test.tsx`
Expected: PASS, 4 tests.

- [ ] **Step 6: Convert the list row**

In `web/src/pages/Requests.tsx:389` replace `{r.truncated ? <Tag color="volcano">{t('已截断')}</Tag> : null}` with `{r.truncated ? <TruncatedHint /> : null}` and add `TruncatedHint` to the existing `./…/components` imports. Leave the neighbouring `captureLabel`, `retry` and `statusLabel` tags as text: they carry data.

- [ ] **Step 7: Convert the preview block**

In `web/src/components/RequestDetail.tsx:18` replace `{truncated ? <Tag color="warning">{t('已截断')}</Tag> : null}` with `{truncated ? <TruncatedHint /> : null}`.

- [ ] **Step 8: Convert the inline `流式终止` suffix**

Replace the `:219-223` item. The suffix is currently concatenated into a string, so it has to become JSX to hold the glyph:

```tsx
<Descriptions.Item label={t('流式终止')}>
  {request.stream ? (
    <Space size={4}>
      <span>{`${request.finishReason || '—'} / done=${request.sawDone ? t('是') : t('否')}`}</span>
      {request.truncated ? <TruncatedHint /> : null}
    </Space>
  ) : (
    '—'
  )}
</Descriptions.Item>
```

- [ ] **Step 9: Pin the locale behaviour at one call site**

Add to `web/src/components/RequestDetail.test.tsx`, inside `describe('RequestDetail header pairs')`:

```tsx
it('renders a truncated preview as a glyph, not a text tag', () => {
  setActiveLang('en-US');
  const html = renderToStaticMarkup(
    <RequestDetail
      request={{
        ...base,
        capture: {
          reason: 'mode:headers',
          createdAt: '2026-11-06T00:00:00Z',
          sseEvents: 0,
          requestOriginal: '{"x":1}',
          truncatedFields: ['requestOriginal'],
        },
      }}
    />,
  );
  setActiveLang('zh-CN');
  // Exactly one badge, in the preview heading. `base` carries no `truncated`,
  // so the 流式终止 suffix cannot be the source and this covers the Preview path.
  expect(html.split('aria-label="Truncated"').length - 1).toBe(1);
  expect(html).not.toContain('已截断');
});

it('omits the truncation badge when truncatedFields names another field', () => {
  const html = renderToStaticMarkup(
    <RequestDetail
      request={{
        ...base,
        capture: {
          reason: 'mode:headers',
          createdAt: '2026-11-06T00:00:00Z',
          sseEvents: 0,
          requestHeaders: { 'x-a': '1' },
          truncatedFields: ['requestOriginal'],
        },
      }}
    />,
  );
  expect(html).not.toContain('aria-label="已截断"');
});
```

The second test also depends on Task 2 collapsing nothing yet — it only asserts the badge is absent, so it holds either way.

- [ ] **Step 10: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass. The four existing header-pair tests still pass because `HeaderDirection` is untouched in this task.

- [ ] **Step 11: Commit**

```bash
git add web/src/components/HintBadge.tsx web/src/components/HintBadge.test.tsx \
  web/src/styles.css web/src/pages/Requests.tsx \
  web/src/components/RequestDetail.tsx web/src/components/RequestDetail.test.tsx
git commit -m "feat(web): draw status hints as locale-stable glyphs"
```

---

### Task 2: One value column with a second line for changed rows

**Files:**
- Modify: `web/src/components/RequestDetail.tsx:40-129` (`HeaderDirection`)
- Test: `web/src/components/RequestDetail.test.tsx`

**Interfaces:**
- Consumes: `TruncatedHint` from Task 1.
- Produces: `export function HeaderDirection(props: { title: string; beforeLabel: string; afterLabel: string; before?: Record<string, string>; after?: Record<string, string>; truncated?: boolean })` — same props, now exported so it can be rendered directly. Task 3 later strips `title` and `truncated` when the panel takes over the heading.

- [ ] **Step 1: Write the failing tests**

Add a new `describe('HeaderDirection')` block to `web/src/components/RequestDetail.test.tsx`. Every assertion counts occurrences, because that is how a one-line row is distinguished from a two-line one in static markup:

```tsx
import { HeaderDirection } from './RequestDetail';

const dir = (before: Record<string, string>, after: Record<string, string>) =>
  renderToStaticMarkup(
    <HeaderDirection title="请求头" beforeLabel="客户端发送" afterLabel="转发到上游" before={before} after={after} />,
  );

describe('HeaderDirection', () => {
  it('draws a repeated header once, with no second line', () => {
    const html = dir({ 'x-same': 'same-value' }, { 'x-same': 'same-value' });
    expect(html.split('same-value').length - 1).toBe(1);
    expect(html).not.toContain('color:var(--gw-warning)');
  });

  it('stacks both values when they differ, the second one painted', () => {
    const html = dir({ 'x-c': 'client-value' }, { 'x-c': 'forwarded-value' });
    expect(html.split('client-value').length - 1).toBe(1);
    expect(html.split('forwarded-value').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('shows a dash above an injected header', () => {
    const html = dir({}, { 'x-api-key': 'sk-injected' });
    expect(html.split('—').length - 1).toBe(1);
    expect(html.split('sk-injected').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('shows a dash below a stripped header', () => {
    const html = dir({ 'accept-encoding': 'gzip, br' }, {});
    expect(html.split('gzip, br').length - 1).toBe(1);
    expect(html.split('—').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('treats an empty value as present rather than missing', () => {
    const html = dir({ 'x-empty': '' }, { 'x-empty': 'filled' });
    expect(html.split('—').length - 1).toBe(0);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('keeps keys that differ only in case as separate rows', () => {
    const html = dir({ Accept: 'a' }, { accept: 'b' });
    expect(html).toContain('Accept');
    expect(html).toContain('accept');
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(2);
  });

  it('renders a single populated map flat, without a second line', () => {
    const html = renderToStaticMarkup(
      <HeaderDirection title="请求头" beforeLabel="客户端发送" afterLabel="转发到上游" before={{ 'x-single': 'single-value' }} />,
    );
    expect(html.split('single-value').length - 1).toBe(1);
    expect(html).not.toContain('color:var(--gw-warning)');
  });
});
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx -t HeaderDirection`
Expected: FAIL — `HeaderDirection` is not exported, so the import fails to resolve.

- [ ] **Step 3: Export the component and drop the comparison columns**

In `web/src/components/RequestDetail.tsx`, change `function HeaderDirection(` to `export function HeaderDirection(` and replace the paired branch. `TruncatedHint` replaces the `已截断` tag in the heading.

The flat fallback must key off the prop being **absent**, not the map being **empty**. Today it reads `const hasBefore = !!before && Object.keys(before).length > 0`, which sends any capture with an empty map into the flat branch and loses the `—` that marks a stripped or injected header. Change both lines to:

```tsx
const hasBefore = before !== undefined;
const hasAfter = after !== undefined;
```

The flat branch then triggers only for older captures that carry one map and omit the other, which is what it exists for. A live capture with an empty map now renders the paired form and shows the dash.

Because the presence test no longer implies content, guard the empty union explicitly so no caller gets an empty bordered table:

```tsx
const keys = Array.from(new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})]));
if (keys.length === 0) return null;
```

Reuse `keys` for the paired rows instead of recomputing the union.

Replace the row model and `Table` with:

```tsx
const rows = Array.from(new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})]))
  .sort()
  .map((name) => ({ name, before: before?.[name], after: after?.[name] }));

const line = (value: string | undefined, label: string, warn: boolean) => (
  <div title={label}>
    <Typography.Text
      code
      style={{ wordBreak: 'break-all', ...(warn ? { color: 'var(--gw-warning)' } : null) }}
    >
      {value ?? '—'}
    </Typography.Text>
  </div>
);
```

and the table body:

```tsx
<Table
  size="small"
  bordered
  pagination={false}
  rowKey="name"
  style={{ marginBottom: 12 }}
  dataSource={rows}
  columns={[
    {
      title: '',
      dataIndex: 'name',
      key: 'name',
      render: (value: string) => (
        <Typography.Text code style={{ wordBreak: 'break-all' }}>{value}</Typography.Text>
      ),
    },
    {
      title: '',
      key: 'value',
      render: (_: unknown, row: (typeof rows)[number]) =>
        row.before === row.after
          ? line(row.after, afterLabel, false)
          : (
              <>
                {line(row.before, beforeLabel, false)}
                {line(row.after, afterLabel, true)}
              </>
            ),
    },
  ]}
/>
```

Key points the tests above pin: the comparison is `row.before === row.after`, so `''` versus `'filled'` differs and both print, while `undefined` versus a value prints the `—` for the missing side; the second line is the only one carrying the warning colour; and both column titles are dropped because the values are now stacked rather than side by side. The `scroll={{ x: true }}` prop goes away with the second column.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx -t HeaderDirection`
Expected: PASS, 7 tests.

- [ ] **Step 5: Update the existing pair tests**

Only the first test in `describe('RequestDetail header pairs')` needs editing. In `renders request and response header pairs with a diff marker for changed keys`: delete the `expect(html.split('已变更').length - 1).toBe(4)` line and rename the test to `renders request and response values for every key`. Keep every other assertion — the four side labels survive as `title` tooltips on the stacked lines, so `客户端发送`, `转发到上游`, `上游返回` and `返回客户端` are still in the markup. Leave the other three tests alone; row shape is now covered by the `HeaderDirection` block from Step 1.

- [ ] **Step 6: Remove the now-unused key**

Delete the `'已变更': 'Changed',` line from `web/src/locales/en-US.ts`. `客户端发送`, `转发到上游`, `上游返回` and `返回客户端` stay: they are the line tooltips.

- [ ] **Step 7: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass.

- [ ] **Step 8: Commit**

```bash
git add web/src/components/RequestDetail.tsx web/src/components/RequestDetail.test.tsx web/src/locales/en-US.ts
git commit -m "feat(web): stack changed header values instead of comparing columns"
```

---

### Task 3: Collapse the header panels

**Files:**
- Modify: `web/src/components/RequestDetail.tsx:252-300`
- Test: `web/src/components/RequestDetail.test.tsx`

**Interfaces:**
- Consumes: `HeaderDirection` from Task 2, `TruncatedHint` from Task 1.
- Produces: no new exports. `HeaderDirection` loses its `title`/`truncated` heading, which moves into the panel label and `extra`.

- [ ] **Step 1: Write the failing tests**

Add to `web/src/components/RequestDetail.test.tsx`:

```tsx
describe('RequestDetail header panels', () => {
  it('titles each panel with its row count and keeps the values collapsed', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1', 'x-b': '2' },
            requestHeadersForwarded: { 'x-a': '1' },
            responseHeadersOriginal: { 'x-r': 'r' },
            responseHeaders: { 'x-r': 'r' },
          },
        }}
      />,
    );
    expect(html).toContain('请求头 (2)');
    expect(html).toContain('响应头 (1)');
    expect(html).not.toContain('x-a');
    expect(html).not.toContain('x-r');
  });

  it('renders no panel when both maps of a direction are empty', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: {},
            requestHeadersForwarded: {},
          },
        }}
      />,
    );
    expect(html).not.toContain('请求头');
    expect(html).not.toContain('响应头');
  });

  it('keeps the truncation glyph visible while collapsed', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1' },
            truncatedFields: ['headerSnapshot'],
          },
        }}
      />,
    );
    expect(html).toContain('请求头 (1)');
    expect(html).toContain('aria-label="已截断"');
  });
});
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx -t "header panels"`
Expected: FAIL — the count is not in the title and `x-a` is present in the markup.

- [ ] **Step 3: Move the heading into the panel and wrap both directions**

Replace the two `<HeaderDirection … />` call sites with one `Collapse`. The label carries the union count — the same number of rows the table draws — and `extra` carries the badge so it stays visible while collapsed:

```tsx
const headerCount = (a?: Record<string, string>, b?: Record<string, string>) =>
  new Set([...Object.keys(a ?? {}), ...Object.keys(b ?? {})]).size;

const requestCount = headerCount(cap.requestHeaders, cap.requestHeadersForwarded);
const responseCount = headerCount(cap.responseHeadersOriginal, cap.responseHeaders);
```

```tsx
<Collapse
  style={{ marginBottom: 12 }}
  items={[
    ...(requestCount > 0
      ? [{
          key: 'request',
          label: `${t('请求头')} (${requestCount})`,
          extra: isTruncated(cap, 'headerSnapshot') ? <TruncatedHint /> : null,
          children: (
            <HeaderDirection
              beforeLabel={t('客户端发送')}
              afterLabel={t('转发到上游')}
              before={cap.requestHeaders}
              after={cap.requestHeadersForwarded}
            />
          ),
        }]
      : []),
    ...(responseCount > 0
      ? [{
          key: 'response',
          label: `${t('响应头')} (${responseCount})`,
          extra: isTruncated(cap, 'headerSnapshot') ? <TruncatedHint /> : null,
          children: (
            <HeaderDirection
              beforeLabel={t('上游返回')}
              afterLabel={t('返回客户端')}
              before={cap.responseHeadersOriginal}
              after={cap.responseHeaders}
            />
          ),
        }]
      : []),
  ]}
/>
```

Add `Collapse` to the antd import.

- [ ] **Step 4: Remove the heading and its now-unused props**

In `web/src/components/RequestDetail.tsx`, delete the `title` and `truncated` props from the `HeaderDirection` signature, delete the `heading` constant, and delete the `{heading}` render from both the flat branch and the paired branch. The panel label and `extra` now carry what the heading carried.

The signature becomes `{ beforeLabel, afterLabel, before, after }`, so the test call sites that still pass the removed props must drop them: in `web/src/components/RequestDetail.test.tsx`, remove `title="请求头"` from the `dir()` helper and from the flat-map test's inline `<HeaderDirection … />`.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx`
Expected: PASS. The `HeaderDirection` tests still pass because they render it directly, outside the collapse.

- [ ] **Step 6: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass. `tsc` is the check that no call site still passes a removed prop.

- [ ] **Step 7: Commit**

```bash
git add web/src/components/RequestDetail.tsx web/src/components/RequestDetail.test.tsx
git commit -m "feat(web): fold the header lists into collapsed panels"
```

---

### Task 4: Whole-branch verification

**Files:** none modified.

- [ ] **Step 1: Run the full gate**

```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```

Expected: all pass. The Go side is untouched, but the embedded bundle changes, so it is rebuilt first.

- [ ] **Step 2: Check the drawer by eye**

Open the Sessions page, open a request with a capture, and confirm: both panels start collapsed and show their counts; expanding shows one value column with orange only on second lines; a truncated capture shows the scissors glyph in the panel header; switching the language to English changes no widths inside the panels.
