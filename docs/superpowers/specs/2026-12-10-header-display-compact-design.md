# Design: compact header display in the request detail drawer

## Intent

The drawer shows each header direction as a four-column table: an untitled
name column, `客户端发送`, `转发到上游`, and an untitled column carrying a
`已变更` tag. Most rows repeat the same value twice — of the 22 request
headers on a live Claude Code request, only two actually differ — so the two
value columns spend most of their width on duplication and push the
informative values into `break-all` wrapping.

One value column fixes the width. Rows that differ grow a second line
instead of a second column, so a repeated header still costs one line and
only a real rewrite costs two. Both lists then fold away behind collapsed
panels, because the drawer is usually opened for the status and the previews,
not the headers.

## Goals

- Each direction renders two columns: name and value.
- A row whose two sides are identical renders one line.
- A row whose two sides differ renders two stacked lines: before on top,
  after below, the second line in the theme's warning colour.
- A key present on one side only is a difference; the absent side renders as
  an em dash in the same warning colour.
- The `已变更` tag column is gone, and neither an arrow nor a caption marks
  the direction — the colour alone says "this value was replaced".
- `请求头` and `响应头` are collapsed by default, each panel titled with its
  row count.
- A truncated snapshot still shows its truncation hint while collapsed.
- `已截断` renders as an icon badge rather than a text tag, so its footprint
  is identical in every locale.
- That rule is written down as a convention: a hint that carries one meaning
  prefers an icon, while tags that carry data stay text.

## Non-goals / anti-goals

- No change to capture, storage, the API, or the recorded maps.
- No change to the preview blocks (`原始请求`, `改写后请求`, …) — they stay
  expanded.
- Old captures holding a single map keep today's flat list; they have no
  before/after to stack.
- Not a general redesign of the drawer.
- Not a conversion of every existing status tag in the console. The
  convention is written down and this change applies it to `已截断`; sweeping
  `已禁用`, `旧数据`, `缓存`, `无流量` and friends is a separate pass.

## Constraints and current behavior

- `HeaderDirection` in `web/src/components/RequestDetail.tsx` is a local
  component taking `title`, `beforeLabel`, `afterLabel`, `before`, `after`,
  `truncated`. It renders a flat single-column `Descriptions` when only one
  side is populated, and otherwise a four-column `Table` over the sorted
  union of keys with a `已变更` tag on differing rows.
- Two call sites: `请求头` (`requestHeaders` → `requestHeadersForwarded`) and
  `响应头` (`responseHeadersOriginal` → `responseHeaders`).
- No `Collapse` is used anywhere in `web/src` today; antd is `^5.22.5`, so
  the `items` API is available and inactive panels are not mounted.
- Existing i18n keys `客户端发送`, `转发到上游`, `上游返回`, `返回客户端`,
  `已变更` are in `web/src/locales/en-US.ts`. `已变更` becomes unused.
- `isTruncated(cap, 'headerSnapshot')` is passed to both directions.

## Approaches considered

1. **Keep two columns, collapse duplicate rows.** Halves the row count but
   keeps the width problem, and a collapsed duplicate is indistinguishable
   from a missing header.
2. **One column showing only the effective (after) value**, with a marker and
   hover to reveal the original. Compact, but the diff needs a hover, which
   is unusable on the mobile width where the drawer is `100%`, and it hides
   exactly the one-sided keys (`x-api-key` injected, `accept-encoding`
   stripped) that make the feature worth having.
3. **One column, second line only for changed rows** (chosen). Repeating rows
   cost one line, changed rows cost two, and the diff needs no interaction.
   Cost: rows differ in height, and a two-line row relies on colour alone to
   say which value won.

## Design

### Value column

The table becomes `名字 | 值` over the same sorted union of keys. For each
key:

- both sides equal → one line holding the value;
- both sides differ → two lines, `before` above and `after` below, the second
  line in warning orange;
- one side missing → the same two-line form, the absent line an `—` in the
  same warning orange.

The one-sided form is deliberate: a stripped header (`accept-encoding`) reads
as the value above and an orange `—` below, an injected header (`x-api-key`)
as a plain `—` above and the orange value below. That is the whole point of
keeping both sides, and it is why dropping the `已变更` column is safe — the
difference is carried by the shape and colour of the row instead of a tag.

### Colour

Two pieces of chrome were considered and dropped: a legend line
(`上：客户端发送 · 下：转发到上游`) and a `↓` prefix on the second line. Both
re-state what the reader already knows once the panel is titled `请求头`, and
both compete with long header values in a 560px drawer. The second line is
instead drawn with `Typography.Text type="warning"` — antd's warning token,
orange under both the default and dark algorithms the app runs — so a changed
row reads as "the first value was replaced by this one" with no caption.

`HeaderDirection` keeps its `beforeLabel`/`afterLabel` props and carries them
on the two lines as `title` tooltips, so the direction stays recoverable on
hover without costing space.

### Panels

Both directions move into one antd `Collapse` with `items`, no
`defaultActiveKey`, so both start collapsed and antd does not mount their
bodies. Each label is `请求头 (22)` using the union count, with the
truncation badge beside it in `extra` so it survives collapsing. A direction
with no data at all yields no item, as today.

### Hints are icons

A text tag is only stable in one language. `已截断` is four characters in
Chinese and nine in English, so the same row is wider or narrower depending on
the locale, and everything after it shifts. A glyph occupies the same box in
every locale.

`已截断` therefore becomes an icon badge: a new `HintBadge` component in
`web/src/components/HintBadge.tsx` renders an `@ant-design/icons` glyph
wrapped in a `Tooltip` whose title is the localized string, with the same
string on `aria-label` so the meaning survives for screen readers and for
`renderToStaticMarkup` tests, where antd tooltips do not emit a `title`
attribute. The visible footprint is the glyph alone.

It replaces all three text tags — the list row in `web/src/pages/Requests.tsx`
and both the preview and header-direction uses in
`web/src/components/RequestDetail.tsx` — and the inline `/ 已截断` suffix in
the `流式终止` row, which becomes JSX so the glyph can follow the text.
The two existing colours (`warning` and `volcano`) collapse into one.

The rule, to be recorded in `AGENTS.md` under the web invariants: a hint that
carries a single meaning is an icon; a tag that carries data — an api name, a
count, a model id, an entity kind — stays text. The localized string stays as
the tooltip and `aria-label`.

### Unchanged paths

A capture carrying only one of the two maps for a direction still renders the
flat single-column list, now inside the collapsed panel. The previews and the
rest of the drawer are untouched.

## Testing

The `Collapse` default means a collapsed panel's body is absent from
`renderToStaticMarkup`, so the row rendering has to be tested where it can be
seen. `HeaderDirection` becomes an exported component and is rendered
directly for:

- identical sides → one line, no warning styling;
- differing values → both values present, the second under the warning class;
- injected key → `—` above the value;
- stripped key → value above `—`;
- each line carries `客户端发送` / `转发到上游` as a `title` tooltip;
- single-map capture → flat list, no second line;
- a truncated snapshot renders the glyph with `已截断` on `aria-label` and no
  visible `已截断` text.

`RequestDetail` tests then cover only the collapsed surface: the panel titles
with counts are present and no header value appears in the markup. The
existing four header tests in `web/src/components/RequestDetail.test.tsx` are
rewritten along that split, and `已变更` assertions are dropped.

## Left to the builder

- Whether the warning line keeps the `code` monospace treatment; keeping it
  is the default so the two lines stay aligned.
- The glyph itself. `ScissorOutlined` reads as "cut off", which is what
  truncation means here, and is distinct enough not to be confused with
  generic warnings; `WarningOutlined` is the safer, blander choice. Pick one
  and keep it identical at all three sites.
- Whether the count in the title is the union of both maps or the number of
  rendered rows — they are the same number today, so pick the union and say
  so in a comment if it is not obvious.
- Panel spacing against the `捕获详情` descriptions block above it.
