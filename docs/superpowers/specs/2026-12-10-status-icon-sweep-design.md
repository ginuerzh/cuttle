# Design: icon sweep for status hints and actions

## Intent

The console carries 34 `Tag`s and 63 `Button`s, of which 23 buttons and none of the
status tags draw a glyph; 40 buttons still carry a text child. A translated label is
not a stable box: `已禁用` is three characters where `Disabled` is eight, so every
status tag and every action button shifts the row it sits in when the operator
switches language. The previous
change proved the fix on one label — `已截断` became a `HintBadge` and the header
panels stopped moving between locales — and left the convention written in
`AGENTS.md`. This sweeps the rest of the surface with the same rule.

The boundary the maintainer set: **badges that carry a number stay text**, and
everything else that an icon can identify unambiguously becomes a glyph. So the route
`{count} dead` badge and the request retry count keep their numbers, while `已禁用`,
`缓存` and the `刷新` action do not keep their words.

## Goals

- Every single-meaning status becomes a glyph with its localized string on the
  tooltip and on `aria-label`.
- Every action button whose verb an icon identifies unambiguously becomes an
  icon-only button with the same tooltip/`aria-label` contract.
- One place decides a status's glyph, tone and wording, so 60 sites cannot drift.
- Glyph tone carries meaning: danger, warning, info, success, muted.
- The rule and its exceptions are recorded in `AGENTS.md`.

## Non-goals / anti-goals

- Not a redesign of the pages, layout, or navigation.
- Badges that carry a number stay text: the route dead count and the retry count.
- Controls that display the current value stay text: the theme and language dropdown
  triggers. Their label *is* the state; a glyph would hide which theme is active.
- Dialog confirm/cancel stay text. Check and cross are already ambiguous across this
  console (`关闭`, `取消`, `确定`), so an icon would be worse than the word.
- No new dependency, no Go change, no API or schema change.

## Constraints and current behavior

- `HintBadge` in `web/src/components/HintBadge.tsx` renders an antd `Tooltip` around a
  focusable `role="img"` span with `aria-label`, an `aria-hidden` inner wrapper, and a
  hardcoded `color: var(--gw-warning)`.
- `--gw-warning` exists in both theme blocks of `web/src/styles.css` (`#d97706` light,
  `#fbbf24` dark). `--gw-text-muted` exists in both.
- `TruncatedHint()` wraps `HintBadge` for the three `已截断` sites; those are the only
  glyph statuses today.
- antd `^5.22.5`, `@ant-design/icons ^5.5.2`. Tests use `renderToStaticMarkup`, where
  antd does not emit a `title` attribute, so `aria-label` is the only assertable
  carrier of the localized string.
- `AGENTS.md` already says: a hint carrying a single meaning is an icon, a tag
  carrying data stays text.

## Approaches considered

1. **Per-site conversion.** Edit each tag and button in place. Least new code, but 60
   sites each hand-write their own tooltip and `aria-label`, and nothing stops the
   next one from choosing a different glyph or colour for `已禁用`.
2. **Two shared components plus a status table** (chosen). `HintBadge` gains a tone
   parameter, `IconAction` owns the button contract, and one module maps a status to
   its glyph, tone and label. Consistency is reviewable in one file, and a test can
   assert the table rather than 60 call sites.
3. **Reskin only.** Keep `Tag`, drop the text, use antd's `icon` prop. Fewest edits,
   but each site still picks its own icon and colour, and buttons are out of reach
   entirely, so the drift problem survives.

## Design

### Semantic tones

`web/src/styles.css` gains three colour variables beside `--gw-warning`, in both theme
blocks. Muted does not need a new variable — `--gw-text-muted` already exists and is
the right grey in both themes.

| tone | light | dark |
| --- | --- | --- |
| `warning` | `#d97706` | `#fbbf24` (existing) |
| `danger` | `#dc2626` | `#f87171` |
| `info` | `#2563eb` | `#60a5fa` |
| `success` | `#16a34a` | `#4ade80` |
| `muted` | `--gw-text-muted` | `--gw-text-muted` |

`HintBadge` takes `tone?: 'warning' | 'danger' | 'info' | 'success' | 'muted'` and optional `style?: CSSProperties`,
defaulting to `warning` so the three existing `已截断` sites keep today's colour
without being touched.

### The status table

A new module `web/src/components/statusIcons.tsx` exports `STATUS` — one entry per
single-meaning status, each holding the glyph, the tone and the localized label. Call
sites say `STATUS.disabled` rather than choosing an icon themselves.

| entry | label key | glyph | tone |
| --- | --- | --- | --- |
| `truncated` | `已截断` | `ScissorOutlined` | warning |
| `disabled` | `已禁用` | `StopOutlined` | muted |
| `deleted` | `已删除` | `MinusCircleOutlined` | danger |
| `cached` | `缓存` | `ThunderboltOutlined` | info |
| `stale` | `旧数据` | `ClockCircleOutlined` | warning |
| `noTraffic` | `无流量` | `MinusOutlined` | muted |
| `noMarker` | `未见到标记` | `QuestionCircleOutlined` | warning |
| `subagent` | `子代理` | `BranchesOutlined` | info |
| `editing` | `编辑模式 · 统计已暂停` | `PauseCircleOutlined` | warning |
| `applying` | `应用中…` | `LoadingOutlined` (spinning) | info |

`TruncatedHint` moves into this module and stays exported from it, so the three
existing call sites change only their import path.

`deleted` and `disabled` both sit on a gateway-key card title and used to be told apart
by their words. Once the words are gone they must not share a tone: `disabled` stays
`muted` (a state, not a fault, per the note below), and `deleted` — an irreversible,
history-only state — takes `danger`.

A hint that is the **only** carrier of its status stays a tab stop (`StatusHint
focusable`), so a keyboard user can focus it and read the tooltip. A hint that repeats
once per row (the `已截断` preview hints, the retry tag) is not a tab stop: a list of a
few dozen rows must not put a few dozen stops between the operator and the controls.
`focusable` therefore defaults to false and is opt-in per site.

`editing` is the one entry whose label is longer than the status it names. Its tooltip
carries the whole `编辑模式 · 统计已暂停` string, so the reason stats stopped is still
one hover away; only the always-visible words go.

### IconAction

`web/src/components/IconAction.tsx` exports `IconAction`, which owns the button
contract so no call site writes it by hand:

```tsx
IconAction({ label, icon, ...buttonProps })
```

It uses `forwardRef` to attach the ref to the underlying antd `Button` (so wrapping it
in `Popconfirm` works cleanly in React 18), renders `type="text"` by default, the icon,
`aria-label={label}`, and wraps it in `Tooltip title={label}`. `type`, `block`,
`disabled`, `loading`, `danger`, `onClick`, `size`, and `style` pass through. `danger` sets `type="text"` plus `danger`, keeping destructive
actions visually distinct.

### What converts

Statuses: every entry in the table above, at these sites — `已禁用` in
`GatewayKeys.tsx:102`, `Usage.tsx:84` and `Usage.tsx:146`; `已删除` in
`GatewayKeys.tsx:100`; `缓存` in `Usage.tsx:147`; `旧数据` in `Usage.tsx:85`;
`无流量` in `Entrypoints.tsx:177`; `未见到标记` in `Entrypoints.tsx:175`; `子代理` in
`RequestDetail.tsx:217`; `编辑模式 · 统计已暂停` in `OverviewToolbar.tsx:73`;
`应用中…` in `Edit.tsx:1739`. These are the only `Tag` sites for those strings.
`Requests.tsx:314` already carries `子代理` as an `aria-label` on an existing icon and
needs no change — the string appears there twice without being a badge.

Actions, by verb — `删除`, `编辑`, `添加` (including `添加网关密钥`), `删除绑定`,
`刷新`, `测试`, `轮换`, `上移`/`下移`, `复制`, `清除`, `清除筛选`, `清除缩放`, plus
`会话`, `重命名`, `模型` and `捕获`. Where the button already carries an icon, it keeps
it and gains the `aria-label`/tooltip contract. `退出` gains a glyph and keeps its word.

### What stays text

- `保存`, `确定`, `取消`, `关闭`, `登录` — form and dialog commits, where the word is the
  affordance.
- `重置统计` — a domain action whose meaning is ambiguous as a bare icon next to generic
  edit/refresh glyphs.
- The `开始捕获` commit in the capture dialog and the `添加网关密钥` call to action inside
  the "no gateway keys configured" alert — prose context, where the action reads as part
  of the sentence.
- `{count} dead` / `正常` in `Routes.tsx` and the retry count in `Requests.tsx` — numbers.
- The theme and language dropdown triggers — they display the current value.
- `重命名`, `模型`, `会话`, `捕获` were listed here while this was a design; the shipped
  branch converts them (see "Implementation record" in the plan). They render
  `EditOutlined`, `AppstoreOutlined`, `HistoryOutlined` and `CameraOutlined`; the
  `重命名` glyph is deliberately the same pencil as `编辑`, because renaming a key is the
  only edit that card offers.
- Data tags: api names, entity kinds (`node`, `entrypoint`), model ids, counts, HTTP
  status codes, key previews, provider types.

### AGENTS.md

The existing web invariant extends from hints to actions: a single-meaning status or
action is a glyph carrying its localized string on tooltip and `aria-label`; numbered
badges, value-displaying controls, dialog commits, alert actions and data tags stay text.
A status glyph that is the only carrier of its status stays focusable so the tooltip can
be reached from the keyboard.

## Testing

- One test per `STATUS` entry: rendered through `HintBadge`, the markup carries
  `aria-label="<zh>"` and the localized string appears exactly once — never as a text
  node. A locale case proves the same glyph renders `aria-label="Disabled"` under
  `en-US`.
- A tone case: `tone="danger"` yields `color:var(--gw-danger)` and the default stays
  `var(--gw-warning)`.
- `IconAction`: renders `aria-label`, renders a disabled button disabled, and passes
  `danger` through.
- `StatusHint`: no `tabindex` by default, `tabindex="0"` with `focusable`, and the
  entrypoints marker-health glyphs assert `tabindex="0"` because the glyph is the only
  carrier of `未见到标记`/`无流量`.
- The retained-text boundary is pinned where it is cheapest: `Routes.tsx`'s badge still
  contains its count, and the retry tag still contains its number.
- Existing page tests that assert a status label as text are updated to assert the
  `aria-label` instead; that is the mechanical bulk of the change.

## Left to the builder

- Glyph choices in the table are mine; a reviewer may prefer another antd outline for
  `deleted` or `noTraffic`. Keep one glyph per status and keep it in the table.
- Whether `已禁用` on a disabled entity is better as `muted` (quiet, factual) or
  `warning` (alarming). Muted is chosen: a disabled entity is a state, not a fault.
- Button density: where an icon-only button sits next to a label that already names the
  object, no extra space needs reserving. Where it stands alone in a toolbar, check the
  hit target is still comfortable at the mobile width.
