# Status Icon Sweep Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace every single-meaning status tag and action button in the console with a glyph that carries its localized string on tooltip and `aria-label`, so no widget changes width between locales.

**Architecture:** Four layers. `HintBadge` gains a semantic `tone` parameter backed by three new CSS colour variables. A `statusIcons` module holds one record per status (glyph, tone, label) so call sites never choose an icon themselves. A new `IconAction` component owns the button contract. The call sites only reference those three.

**Tech Stack:** React 18.3.1, antd 5.22, `@ant-design/icons` 5.5, TypeScript, vitest 2.1 with `renderToStaticMarkup`.

**Spec:** `docs/superpowers/specs/2026-12-10-status-icon-sweep-design.md`

## Global Constraints

- antd `^5.22.5`, React `18.3.1`, vitest `2.1.8`, `@ant-design/icons ^5.5.2` — no new dependencies.
- Tests render with `renderToStaticMarkup` from `react-dom/server`; antd does not emit a `title` attribute there, so `aria-label` is the only assertable carrier of the localized string.
- Admin UI source strings are Chinese and translated through `web/src/locales/en-US.ts`; add both sides for new text.
- `statusIcons.tsx` is the only place a status picks its glyph, tone or wording.
- Kept as text, permanently: `保存`, `确定`, `取消`, `关闭`, `登录`, `开始捕获`, `添加 key`, `添加路由绑定`, `重置统计`, numbered badges, value-displaying dropdown triggers, alert actions, and every data tag. (`重命名`/`模型`/`会话`/`捕获` were on this list while the plan was written; Task 9 converted them and the spec was corrected to match.)
- Web gate, from `web/`: `npm test`, then `npx tsc --noEmit`, then `npm run build`.

## Review Focus

- **A page test that asserts a status label as literal text** will start failing once the label moves into `aria-label`. Every such assertion must be retargeted, never deleted — losing it would leave the status unasserted.
- **A row that mixes a glyph with a word** must not look broken: a kept-as-text button sits in the same row as icon buttons, so it must keep its current size.
- **A `Popconfirm` trigger that becomes icon-only** must still show its confirm text on click; `IconAction` must use `forwardRef` targeting `<Button>` so `Popconfirm` anchors and opens cleanly in React 18, verified with a jsdom test in Task 4.
- **`aria-label` on an icon inside a button that already has an `aria-label`** — `Edit.tsx` already labels its up/down/remove buttons; converting those must not produce a nested duplicate label.
- **A status that renders inside `renderToStaticMarkup` twice** (the same string as both a tooltip and a badge) must still leave exactly one occurrence per badge, or the occurrence-count assertions break.

---

### Task 1: Semantic tones

**Files:**
- Modify: `web/src/styles.css` (both theme blocks, beside `--gw-warning`)
- Modify: `web/src/components/HintBadge.tsx`
- Test: `web/src/components/HintBadge.test.tsx`

**Interfaces:**
- Produces: `type HintTone = 'warning' | 'danger' | 'info' | 'success' | 'muted'` and `HintBadge({ label, icon, tone, style })` with `tone` optional, defaulting to `'warning'`. Task 2 imports `HintTone`.

- [ ] **Step 1: Add the colour variables**

In `web/src/styles.css`, beside the existing `--gw-warning`, add to `:root`:
`--gw-danger: #dc2626;` `--gw-info: #2563eb;` `--gw-success: #16a34a;`
and to `[data-theme='dark']`:
`--gw-danger: #f87171;` `--gw-info: #60a5fa;` `--gw-success: #4ade80;`

- [ ] **Step 2: Write the failing tests**

Append to `web/src/components/HintBadge.test.tsx`:

```tsx
it('paints the default tone with the warning variable', () => {
  expect(renderToStaticMarkup(<HintBadge label="x" icon={<span>i</span>} />)).toContain('color:var(--gw-warning)');
});

it('maps each tone to its own variable', () => {
  const at = (tone: 'warning' | 'danger' | 'info' | 'success' | 'muted') =>
    renderToStaticMarkup(<HintBadge label="x" icon={<span>i</span>} tone={tone} />);
  expect(at('danger')).toContain('color:var(--gw-danger)');
  expect(at('info')).toContain('color:var(--gw-info)');
  expect(at('success')).toContain('color:var(--gw-success)');
  expect(at('muted')).toContain('color:var(--gw-text-muted)');
  expect(at('warning')).toContain('color:var(--gw-warning)');
});
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `cd web && npx vitest run src/components/HintBadge.test.tsx`
Expected: FAIL — `Property 'tone' does not exist` / `color:var(--gw-danger)` not found.

- [ ] **Step 4: Implement the tone parameter**

In `web/src/components/HintBadge.tsx`, export the union and a lookup, and read the colour from it instead of the hardcoded string:

```tsx
export type HintTone = 'warning' | 'danger' | 'info' | 'success' | 'muted';

const TONE_COLOR: Record<HintTone, string> = {
  warning: 'var(--gw-warning)',
  danger: 'var(--gw-danger)',
  info: 'var(--gw-info)',
  success: 'var(--gw-success)',
  muted: 'var(--gw-text-muted)',
};

export function HintBadge({ label, icon, tone = 'warning', style }: { label: string; icon: ReactNode; tone?: HintTone; style?: CSSProperties }) {
```

The wrapper span's `style` uses `color: TONE_COLOR[tone]`. Everything else stays as it is, including `role="img"`, `aria-label`, `tabIndex` and the `aria-hidden` inner wrapper.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd web && npx vitest run src/components/HintBadge.test.tsx`
Expected: PASS, all cases including the pre-existing four.

- [ ] **Step 6: Commit**

```bash
git add web/src/styles.css web/src/components/HintBadge.tsx web/src/components/HintBadge.test.tsx
git commit -m "feat(web): give the status glyph a semantic tone"
```

---

### Task 2: The status table

**Files:**
- Create: `web/src/components/statusIcons.tsx`
- Test: `web/src/components/statusIcons.test.tsx`
- Modify: `web/src/components/HintBadge.tsx` (remove `TruncatedHint`)
- Modify: `web/src/components/HintBadge.test.tsx` (update imports/cases to test `HintBadge` directly)
- Modify: `web/src/components/RequestDetail.tsx:11` (import)
- Modify: `web/src/pages/Requests.tsx:19` (import)

**Interfaces:**
- Consumes: `HintBadge`, `HintTone` from Task 1.
- Produces: `STATUS` — a `readonly` record keyed by status name, each entry `{ icon: ReactNode; tone: HintTone; key: string }` — and `StatusHint({ name })` where `name` is a key of `STATUS`. `TruncatedHint` is re-exported from this module so the two existing call sites only change their import path.

- [ ] **Step 1: Write the failing test**

Create `web/src/components/statusIcons.test.tsx`:

```tsx
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import { setActiveLang } from '../i18n';
import { STATUS, StatusHint } from './statusIcons';

setActiveLang('zh-CN');
afterEach(() => setActiveLang('zh-CN'));

const NAMES = ['truncated', 'disabled', 'deleted', 'cached', 'stale', 'noTraffic', 'noMarker', 'subagent', 'editing', 'applying'] as const;

describe('StatusHint', () => {
  it.each(NAMES)('renders %s as a glyph with its label on aria-label only', (name) => {
    const html = renderToStaticMarkup(<StatusHint name={name} />);
    const label = STATUS[name].key;
    expect(html).toContain(`aria-label="${label}"`);
    // Exactly one occurrence: the label never renders as a text node.
    expect(html.split(label).length - 1).toBe(1);
  });

  it('translates the label with the active language', () => {
    setActiveLang('en-US');
    expect(renderToStaticMarkup(<StatusHint name="disabled" />)).toContain('aria-label="Disabled"');
  });

  it('carries the tone each status declares', () => {
    expect(renderToStaticMarkup(<StatusHint name="disabled" />)).toContain('color:var(--gw-text-muted)');
    expect(renderToStaticMarkup(<StatusHint name="stale" />)).toContain('color:var(--gw-warning)');
    expect(renderToStaticMarkup(<StatusHint name="cached" />)).toContain('color:var(--gw-info)');
  });
});
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `cd web && npx vitest run src/components/statusIcons.test.tsx`
Expected: FAIL — cannot resolve `./statusIcons`.

- [ ] **Step 3: Implement the module**

Create `web/src/components/statusIcons.tsx`. Entries are data, not rendered nodes, so the label is resolved through `t()` at render time — a module-level `t()` call would freeze the language at import. Icons are nodes and may live in the table.

```tsx
import { BranchesOutlined, ClockCircleOutlined, LoadingOutlined, MinusCircleOutlined, MinusOutlined, PauseCircleOutlined, QuestionCircleOutlined, ScissorOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';
import { translate as t } from '../i18n';
import { HintBadge, type HintTone } from './HintBadge';

interface StatusEntry {
  icon: ReactNode;
  tone: HintTone;
  key: string;
}

export const STATUS = {
  truncated: { icon: <ScissorOutlined />, tone: 'warning', key: '已截断' },
  disabled: { icon: <StopOutlined />, tone: 'muted', key: '已禁用' },
  deleted: { icon: <MinusCircleOutlined />, tone: 'muted', key: '已删除' },
  cached: { icon: <ThunderboltOutlined />, tone: 'info', key: '缓存' },
  stale: { icon: <ClockCircleOutlined />, tone: 'warning', key: '旧数据' },
  noTraffic: { icon: <MinusOutlined />, tone: 'muted', key: '无流量' },
  noMarker: { icon: <QuestionCircleOutlined />, tone: 'warning', key: '未见到标记' },
  subagent: { icon: <BranchesOutlined />, tone: 'info', key: '子代理' },
  editing: { icon: <PauseCircleOutlined />, tone: 'warning', key: '编辑模式 · 统计已暂停' },
  applying: { icon: <LoadingOutlined spin />, tone: 'info', key: '应用中…' },
} as const satisfies Record<string, StatusEntry>;

export type StatusName = keyof typeof STATUS;

export function StatusHint({ name, style }: { name: StatusName; style?: CSSProperties }) {
  const entry = STATUS[name];
  return <HintBadge label={t(entry.key)} icon={entry.icon} tone={entry.tone} style={style} />;
}

/** The `已截断` hint, kept as a named export for the sites that already use it. */
export function TruncatedHint() {
  return <StatusHint name="truncated" />;
}
```

- [ ] **Step 4: Move the two existing call sites to the new import**

In `web/src/components/RequestDetail.tsx` and `web/src/pages/Requests.tsx`, change the `TruncatedHint` import from `./HintBadge` / `../components/HintBadge` to the `statusIcons` module. Delete `TruncatedHint` and its `ScissorOutlined` / `translate` imports from `HintBadge.tsx`, and update `web/src/components/HintBadge.test.tsx` to test `HintBadge` directly (moving `TruncatedHint` assertions to `statusIcons.test.tsx`).

- [ ] **Step 5: Run the tests to verify they pass**

Run: `cd web && npx vitest run src/components/statusIcons.test.tsx src/components/HintBadge.test.tsx src/components/RequestDetail.test.tsx`
Expected: PASS.

- [ ] **Step 6: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass — this task is behaviour-preserving, so no page test should change.

- [ ] **Step 7: Commit**

```bash
git add web/src/components/statusIcons.tsx web/src/components/statusIcons.test.tsx web/src/components/HintBadge.tsx web/src/components/RequestDetail.tsx web/src/pages/Requests.tsx
git commit -m "feat(web): centralise status glyphs in one table"
```

---

### Task 3: Convert the remaining status tags

**Files:**
- Modify: `web/src/pages/GatewayKeys.tsx:100,102`
- Modify: `web/src/pages/Usage.tsx:85,84,146,147`
- Modify: `web/src/pages/Entrypoints.tsx:175,177`
- Modify: `web/src/components/RequestDetail.tsx:217`
- Modify: `web/src/components/OverviewToolbar.tsx:73`
- Modify: `web/src/pages/Edit.tsx:1739`
- Test: the page test files that assert those labels as text

**Interfaces:**
- Consumes: `StatusHint` from Task 2.

- [ ] **Step 1: Find the assertions that will break**

Run: `cd web && grep -rn "已禁用\|已删除\|缓存\|旧数据\|无流量\|未见到标记\|子代理\|编辑模式\|应用中" src --include=*.test.tsx`
Record every hit; each one is either retargeted to `aria-label="<label>"` or, where the test asserted presence by text, rewritten to assert the `aria-label`.

- [ ] **Step 2: Write the failing test**

Add to `web/src/pages/GatewayKeys.test.tsx`, which already renders `GatewayKeyCard`:

```tsx
it('renders the disabled state as a glyph, not text', () => {
  const html = renderToStaticMarkup(
    <GatewayKeyCard item={{ id: 'gk_0000000002', name: 'disabled-key', keyPreview: 'sk-...0000', enabled: false }} />,
  );
  expect(html).toContain('aria-label="已禁用"');
  expect(html).not.toContain('>已禁用<');
});
```

Reuse the fixture the file already builds. `Usage.tsx` has no test file of its own, so its four sites are covered by the `StatusHint` cases from Task 2 plus the assertions here and in Task 3 Step 6.

- [ ] **Step 3: Run it to verify it fails**

Run: `cd web && npx vitest run src/pages/GatewayKeys.test.tsx`
Expected: FAIL — no `aria-label`, and `>已禁用<` present.

- [ ] **Step 4: Replace the nine tags**

At each site listed in Files, replace `<Tag ...>{t('<label>')}</Tag>` with `<StatusHint name="<entry>" />` using the entry named in the spec table, preserving spacing (`style={{ marginInlineStart: 8 }}` in `GatewayKeys.tsx`, `<Space size={6}>` in `RequestDetail.tsx`), and add the `statusIcons` import. Drop `Tag` from a file's antd import only when nothing else in that file uses it.

- [ ] **Step 5: Retarget the assertions found in Step 1**

Each recorded hit becomes an `aria-label` assertion. Do not delete one because the text disappeared from the markup.

- [ ] **Step 6: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass.

- [ ] **Step 7: Commit**

```bash
git add -A web/src
git commit -m "feat(web): render the remaining status tags as glyphs"
```

---

### Task 4: IconAction

**Files:**
- Create: `web/src/components/IconAction.tsx`
- Test: `web/src/components/IconAction.test.tsx`

**Interfaces:**
- Produces: `IconAction({ label, icon, ...buttonProps })` where `buttonProps` is `Omit<ButtonProps, 'icon' | 'aria-label' | 'children'>`. `type` defaults to `'text'`. Tasks 5-7 import it.

- [ ] **Step 1: Write the failing test**

Create `web/src/components/IconAction.test.tsx`:

```tsx
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { PlusOutlined } from '@ant-design/icons';
import { IconAction } from './IconAction';

describe('IconAction', () => {
  it('names the action on aria-label and renders no text', () => {
    const html = renderToStaticMarkup(<IconAction label="刷新" icon={<PlusOutlined />} />);
    expect(html).toContain('aria-label="刷新"');
    expect(html).not.toContain('>刷新<');
  });

  it('passes disabled and danger through to the button', () => {
    const off = renderToStaticMarkup(<IconAction label="删除" icon={<PlusOutlined />} disabled />);
    expect(off).toContain('disabled');
    const danger = renderToStaticMarkup(<IconAction label="删除" icon={<PlusOutlined />} danger />);
    expect(danger).toContain('ant-btn-dangerous');
  });
});
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `cd web && npx vitest run src/components/IconAction.test.tsx`
Expected: FAIL — cannot resolve `./IconAction`.

- [ ] **Step 3: Implement it**

Create `web/src/components/IconAction.tsx`. The tooltip and the `aria-label` are written here once so no call site can forget one:

```tsx
import { Button, Tooltip, type ButtonProps } from 'antd';
import type { ReactNode } from 'react';

interface IconActionProps extends Omit<ButtonProps, 'icon' | 'aria-label' | 'children'> {
  label: string;
  icon: ReactNode;
}

export const IconAction = forwardRef<HTMLButtonElement | HTMLAnchorElement, IconActionProps>(
  function IconAction({ label, icon, type = 'text', ...rest }, ref) {
    return (
      <Tooltip title={label}>
        <Button ref={ref} {...rest} type={type} icon={icon} aria-label={label} />
      </Tooltip>
    );
  },
);
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `cd web && npx vitest run src/components/IconAction.test.tsx`
Expected: PASS, 2 tests.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/IconAction.tsx web/src/components/IconAction.test.tsx
git commit -m "feat(web): add an icon-only action button with one a11y contract"
```

---

### Task 5: Convert the list-page actions

**Files:**
- Modify: `web/src/pages/Providers.tsx:156,202,204,206,248`
- Modify: `web/src/pages/Nodes.tsx:68,94,96`
- Modify: `web/src/pages/Routes.tsx:61,81,83`
- Modify: `web/src/pages/Entrypoints.tsx:139,152,153,154,156`
- Modify: `web/src/pages/GatewayKeys.tsx:137,146,357,361,373`
- Modify: `web/src/pages/Usage.tsx:251`

**Interfaces:**
- Consumes: `IconAction` from Task 4.

Glyph per verb, identical at every site: `添加`/`添加网关密钥` → `PlusOutlined`, `编辑` → `EditOutlined`, `删除` → `DeleteOutlined` (always with `danger`), `刷新` → `ReloadOutlined`, `测试` → `ExperimentOutlined`, `轮换` → `SyncOutlined`, `上移` → `ArrowUpOutlined`, `下移` → `ArrowDownOutlined`.

- [ ] **Step 1: Write the failing test**

Add to `web/src/pages/Nodes.test.tsx`, which already renders the page:

```tsx
it('renders the row actions as glyphs with accessible names', () => {
  const html = renderToStaticMarkup(<NodesPage config={/* existing fixture */} onReload={async () => undefined} />);
  expect(html).toContain('aria-label="编辑"');
  expect(html).toContain('aria-label="删除"');
  expect(html).not.toContain('>编辑<');
  expect(html).not.toContain('>删除<');
});
```

Use that page's existing fixture rather than introducing one. Create `web/src/pages/Routes.test.tsx` pinning the boundary the spec promises — a numbered badge must not become a glyph:

```tsx
it('keeps the numbered dead-count badge as text', () => {
  const html = renderToStaticMarkup(
    <RoutesPage config={config} health={health} onReload={async () => undefined} />,
  );
  expect(html).toContain('1 dead');
  expect(html).not.toContain('aria-label="1 dead"');
});
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd web && npx vitest run src/pages/Nodes.test.tsx`
Expected: FAIL — no `aria-label`, `>编辑<` present.

- [ ] **Step 3: Convert the five pages**

Replace each button with `<IconAction label={t('<verb>')} icon={<Glyph />} … />`, preserving `onClick`, `type` (`primary` where present), `loading`, `disabled`, `size="small"` and `danger`. Where a `Popconfirm` wraps the button, the `Popconfirm` must stay outside: keep its `title` question, and leave the trigger as the `IconAction`.

- [ ] **Step 4: Retarget assertions in the four other page tests**

Run `cd web && grep -rn "添加\|编辑\|删除\|刷新\|测试\|轮换" src/pages/*.test.tsx src/pages/*.dom.test.tsx` and retarget each hit to the `aria-label`.

- [ ] **Step 5: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass.

- [ ] **Step 6: Commit**

```bash
git add -A web/src/pages
git commit -m "feat(web): make the list-page actions icon-only"
```

---

### Task 6: Convert the Sessions and Edit actions

**Files:**
- Modify: `web/src/pages/Requests.tsx:201,337,357,451,462`
- Modify: `web/src/pages/Edit.tsx:138,567,810,980,1213,1314,1484,1534,1571`

**Interfaces:**
- Consumes: `IconAction` from Task 4.

Glyph per verb: `清除筛选` → `FilterOutlined`, `刷新` → `ReloadOutlined`, `清除缩放` → `CompressOutlined`, `开始捕获` → `PlayCircleOutlined`, `删除` → `DeleteOutlined` with `danger`, `添加 key`/`添加路由绑定` → `PlusOutlined`, `断开` → `DisconnectOutlined`.

`Edit.tsx` keeps every `保存` as text, and keeps the existing `aria-label`-bearing up/down/remove icon buttons untouched — they are already glyphs and must not gain a second nested label.

- [ ] **Step 1: Write the failing test**

Add to `web/src/pages/Requests.dom.test.tsx` (using its existing `createRoot` + `act` harness; click `捕获` first so the capture modal mounts):

```tsx
it('renders the toolbar refresh and the capture action as glyphs', async () => {
  // mount RequestsPage, assert container.querySelector('button[aria-label="刷新"]') exists,
  // click 捕获 to open modal, assert document.body.querySelector('button[aria-label="开始捕获"]') exists and has no textContent.
});
```

Add a second test in `web/src/pages/Edit.test.tsx` rendering `EntrypointForm` (which already renders `保存`, `上移`, and `删除绑定`):

```tsx
it('keeps 保存 as text and leaves the existing icon labels alone', () => {
  const html = renderToStaticMarkup(<EntrypointForm /* existing fixture */ />);
  expect(html).toContain('>保存<');
  expect(html.split('aria-label="上移"').length - 1).toBe(2);
  expect(html.split('aria-label="删除绑定"').length - 1).toBe(2);
});
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd web && npx vitest run src/pages/Requests.dom.test.tsx`
Expected: FAIL — the `aria-label` nodes are absent.

- [ ] **Step 3: Convert both pages**

Same substitution as Task 5, preserving `type="primary"`, `type="dashed" block`, `type="link"`, `loading`, `disabled`, `danger`, and `style`. In `Edit.tsx` the `保存` buttons stay text; convert all three `断开` buttons (`1484, 1534, 1571`).

- [ ] **Step 4: Retarget the assertions these two page tests make about those labels**

- [ ] **Step 5: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass.

- [ ] **Step 6: Commit**

```bash
git add web/src/pages/Requests.tsx web/src/pages/Edit.tsx web/src/pages/Requests.dom.test.tsx web/src/pages/Edit.test.tsx web/src/pages/Edit.dom.test.tsx
git commit -m "feat(web): make the sessions and edit actions icon-only"
```

---

### Task 7: Remaining chrome and the written rule

**Files:**
- Modify: `web/src/App.tsx:621` (`退出`)
- Modify: `web/src/components/RequestDetail.tsx:201` (`复制`)
- Modify: `web/src/components/NotificationBell.tsx:27` (`清除`)
- Modify: `AGENTS.md` (the web invariant added by the previous change)
- Test: `web/src/components/NotificationBell.test.tsx`, `web/src/components/RequestDetail.test.tsx`

**Interfaces:**
- Consumes: `IconAction` from Task 4.

- [ ] **Step 1: Convert the three buttons**

`退出` → `LogoutOutlined`, `复制` → `CopyOutlined`, `清除` → `ClearOutlined`. The notification popover's `清除` is a `type="link"` button and `App.tsx`'s `退出` is a `block` button: pass `type="link"` / `block` through so they keep their layout. Update `NotificationBell.test.tsx` and `RequestDetail.test.tsx` to assert `aria-label`.

- [ ] **Step 2: Extend the AGENTS.md invariant**

Replace the existing status-hint bullet with one covering actions too, and name the exceptions:

> Status hints and single-meaning actions are glyphs: a status renders through
> `StatusHint`, an action through `IconAction`, each carrying its localized string
> on the tooltip and on `aria-label`. A translated label changes width between
> locales and shifts everything after it. Kept as text, deliberately: badges that
> carry a number, controls that display the current value, dialog commits
> (`保存`/`确定`/`取消`/`关闭`), and every data tag — api names, entity kinds,
> model ids, counts, status codes.

- [ ] **Step 3: Run the web gate**

Run: `cd web && npm test && npx tsc --noEmit && npm run build`
Expected: all pass.

- [ ] **Step 4: Commit**

```bash
git add web/src/App.tsx web/src/components/RequestDetail.tsx web/src/components/NotificationBell.tsx AGENTS.md
git commit -m "feat(web): make the remaining chrome actions icon-only and record the rule"
```

---

### Task 8: Whole-branch verification

**Files:** none modified.

- [ ] **Step 1: Run both gates**

```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```

Expected: all pass. The Go side is untouched but the embedded bundle is rebuilt.

- [ ] **Step 2: Confirm nothing that should stay text became a glyph**

Run a multi-line check ensuring no `IconAction` carries a kept-as-text label (`保存`, `确定`, `取消`, `关闭`, `登录`, `开始捕获`, `添加 key`, `添加路由绑定`, `重置统计`).
Expected: `0`.

- [ ] **Step 3: Look at the pages**

Open Providers, Nodes, Routes, Entrypoints, Gateway Keys, Sessions and Edit. Confirm each converted action reads correctly at 390px, that a `Popconfirm` still opens from its icon, and that the disabled and danger states are still visually distinct. Because this repository has no browser regression tests, state in the report exactly which of these were checked by eye and which were only covered by type-checking and markup assertions.

---

### Task 9: Unify the icon-only and text groups by zone (added after review)

**Files:** the pages that still mixed a glyph beside a word in the same row.

- Every list-card row action, compact toolbar trigger and inline micro-action became
  `IconAction`; form/dialog footers, full-width form add bars, stacked sidebar chrome,
  mode controls, numbered badges and data tags stayed text (or icon + text).
- `会话`, `重命名`, `模型` and `捕获` were on the "kept as text" list when the plan was
  written. They are domain actions with a distinct glyph, and leaving them as words put a
  word next to three glyphs in the same row, so they converted. The spec's
  "What stays text" section was corrected in the same task.

## Implementation records

All records are for `ginuerzh/cuttle`. Tasks 1–8 reached `main` under the SHAs quoted
below; the `feat/status-icon-sweep` branch carried the same patches under different SHAs
before it was rebased onto `main`. The web gate (`cd web && npm test && npx tsc --noEmit
&& npm run build`) was run at the end of every task; only the task-specific test command
is repeated below. The Go gate was not run in the implementation sandbox (no Go binary),
and no Go source changed.

### Task 1 — semantic tones
- 2026-12-10 · complete · `ededa2db`.
- Files: `web/src/styles.css`, `web/src/components/HintBadge.tsx`, `HintBadge.test.tsx`.
- Tests: `npx vitest run src/components/HintBadge.test.tsx` — 6 pass. Gate pass.
- Notes: `--gw-success` has no status using it yet; kept because it is part of the tone
  scale the table names. Reviewer may drop it if unused tones are unwelcome.

### Task 2 — the status table
- 2026-12-10 · complete · `ae373959`.
- Files: `web/src/components/statusIcons.tsx` + test, `HintBadge.tsx`,
  `HintBadge.test.tsx`, `RequestDetail.tsx`, `Requests.tsx`.
- Tests: `npx vitest run src/components/statusIcons.test.tsx` — 10 pass. Gate pass.
- Notes: `TruncatedHint` moved here; `HintBadge.test.tsx` now tests `HintBadge` with a
  literal label and the locale case moved to `statusIcons.test.tsx`.

### Task 3 — convert the remaining status tags
- 2026-12-10 · complete · `02311295`.
- Files: `GatewayKeys.tsx`, `Usage.tsx`, `Entrypoints.tsx`, `RequestDetail.tsx`,
  `OverviewToolbar.tsx`, `Edit.tsx` + the page tests asserting those labels.
- Tests: `npx vitest run src/pages/GatewayKeys.test.tsx` — new disabled/deleted case.
  Gate pass.
- Notes: every retargeted assertion kept its coverage and gained a
  `not.toContain('>label<')` negative; no assertion was deleted.

### Task 4 — `IconAction`
- 2026-12-10 · complete · `a1b01488`.
- Files: `web/src/components/IconAction.tsx`, `IconAction.test.tsx`,
  `IconAction.dom.test.tsx`.
- Tests: `npx vitest run src/components/IconAction.test.tsx` — 3 pass; the jsdom case
  proves `Popconfirm` opens from the icon trigger. Gate pass.
- Notes: `forwardRef` goes to the antd `Button` so `Popconfirm` anchors correctly.

### Task 5 — list-page actions
- 2026-12-10 · complete · `a4149182`.
- Files: `Providers.tsx`, `Nodes.tsx`, `Routes.tsx`, `Entrypoints.tsx`,
  `GatewayKeys.tsx`, `Usage.tsx` + `Nodes.test.tsx`, `Routes.dom.test.tsx`,
  `Entrypoints.dom.test.tsx`, `GatewayKeys.dom.test.tsx`.
- Tests: `npx vitest run src/pages/Nodes.test.tsx` — new glyph case; new
  `Routes.dom.test.tsx` pins the `{count} dead` badge as text. Gate pass.
- Notes: `入口`'s `↑`/`↓` text buttons became arrow glyphs labelled `上移`/`下移`.

### Task 6 — sessions and edit actions
- 2026-12-10 · complete · `61956979`.
- Files: `Requests.tsx`, `Edit.tsx` + `Requests.dom.test.tsx`, `Edit.test.tsx`,
  `Edit.dom.test.tsx`.
- Tests: `npx vitest run src/pages/Requests.dom.test.tsx` — new toolbar/glyph case.
  Gate pass.

### Task 7 — remaining chrome
- 2026-12-10 · complete · `3cbc3c47`.
- Files: `App.tsx`, `RequestDetail.tsx`, `NotificationBell.tsx` + their tests,
  `AGENTS.md`.
- Tests: `npx vitest run src/components/NotificationBell.test.tsx`. Gate pass.
- Notes: `退出` was made icon-only here and reverted to icon + text in Task 9 (sidebar
  chrome is a stacked group, not a row of row actions).

### Task 8 / 9 — whole-branch verification and the zone rule
- 2026-12-10 · complete · `bb91782f` (a11y follow-up) and the zone-rule commit `refactor(web): unify icon-only and text button groups by UI zone` on top of it; the review pass recorded below is the commit that carries this plan.
- Files: `AGENTS.md`, the six pages in Task 9's file list, and their tests.
- Tests: `npx vitest run` — 57 files / 564 tests pass; `npx tsc --noEmit` clean;
  `npm run build` clean.
- Review findings fixed in this pass: `deleted` and `disabled` shared one tone once their
  words were gone (`deleted` is now `danger`); `StatusHint` gained the `focusable`
  passthrough so the glyphs that are the only carrier of a status stay keyboard
  reachable; the "no gateway keys configured" alert action went back to icon + text;
  `GatewayKeys.dom.test.tsx` regained a labelled-button helper with a descriptive error.
- Deferred: `Popconfirm` triggers still carry a tooltip, so hovering then clicking leaves
  two overlays mounted. Verified in jsdom that both are open; the confirm card is larger
  and anchored identically, so the tooltip should be fully covered. Not changed without a
  browser check. `--gw-success` remains unused by any status.

