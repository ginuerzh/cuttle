# Session Observability v2（多指标趋势、维度下钻与框选缩放）— Design

Date: 2026-12-12
Repository: `ginuerzh/cuttle`
Status: reviewed
Target Path: `docs/superpowers/specs/2026-12-12-session-observability-v2-design.md`

## Intent

当前「会话」页（`web/src/pages/Requests.tsx`）仅提供两类割裂的视图：

1. `GET /api/stats/series` 只按时间桶统计 `requests` 与 `errors`，`SessionChart.tsx` 固定 48px 高且仅支持单击单桶缩放；
2. `GET /api/stats/errors`（`ErrorSummary`）忽略页面的实体/质量筛选条件，导致上方错误概览与下方列表、趋势图口径不一致；
3. `requests` 与 `request_attempts` 表中已沉淀的 `ttft_ms`、`cached_tokens`、`retries`、`truncated`、`finish_reason` 等字段，以及后端 `handlers_stats.go` 已实现的 `finish` / `truncated` / `early` 过滤器，在会话观测层面均未被聚合利用。

本设计在**零数据库改表（Zero Schema Migration）**、**零新增前端图表依赖**的前提下，将「会话」页升级为统一的 Filter-Aware 可观测工作台：一次筛选驱动 KPI 概览、4 模式趋势图、多维分布条与请求明细列表，并支持趋势图拖拽框选与维度点击交叉过滤。

## Goals

- **统一口径的 Filter-Aware 聚合层**：`GET /api/stats/series`、`GET /api/stats/breakdown`（新增）与 `GET /api/requests` 全部复用 `Server.requestFilter` 与 `stats.Filter.where()`，图表、KPI、分布条与明细列表永远一致。
- **多指标时间序列（`GET /api/stats/series`）**：向后兼容扩展 `SeriesPoint`，在同一接口中返回流量/错误、Token/缓存、TTFT 分位数/吐字速率、质量异常（重试/截断/早停）等指标。
- **维度分布与 KPI 接口（`GET /api/stats/breakdown`）**：在当前 `Filter` 下一次返回窗口汇总 KPI（含上一等长周期的 Delta 对比基线）及按 **7 个与前端筛选器严格 1:1 对应的维度**（`node` / `provider` / `route` / `client_model` / `gateway_key` / `finish_reason` / `error_class`）聚合的 Top-N 分组。
- **`SessionChart.tsx` 升级**：纯内联 SVG，支持 4 种指标切换（`traffic` / `tokens` / `latency` / `quality`）、复用 `balanceLine.ts` 的 `monotonePath` 渲染 TTFT 折线、HTML 浮动 Tooltip、Pointer Events 横向拖拽框选缩放与多级缩放栈（`zoomStack`）。
- **`Requests.tsx` 信息架构收敛**：精简主筛选栏，将低频及质量筛选（含 `finish` / `truncated` / `early`）收入「更多筛选」Popover，新增 Active Filter Chips（白名单 URL 参数同步）、`KpiStrip` 与可折叠 `BreakdownPanel`，点击任意分组条或异常数字直接回写筛选状态。

## Non-goals

- **不做数据库 Schema 变更**：不新增 `conversation_id` / `agent_id` 列，多轮对话聚合视图（Phase 2）作为独立提案推进。
- **不改 `rollups` / `key_rollups` 结构**：窗口上限仍受 `retainRequests`（默认 168h）约束，长周期 Rollup 扩展留待后续。
- **不移除或破坏 `/api/stats/errors` 与 `/api/stats/summary`**：保留现有接口兼容外部调用方；会话页自身改用 Filter-Aware 新接口。
- **不引入外部图表库**（如 ECharts / Recharts / Chart.js）：全部可视化保持零依赖纯 SVG + HTML 浮层，确保 SSR 与现有 Vitest 测试轻量运行。
- **不做 WebSocket 实时推流刷新**：沿用会话页现有的手动/筛选触发刷新机制。

## Anti-goals

- KPI、趋势图、分布面板与明细列表之间**绝不允许出现筛选口径不一致**（特别是 `entrypoint` 阴影排除、`failedExpr` 与 `earlyFinishExpr` 必须复用唯一常量）。
- **绝不**在 `groupBy` 中暴露前端无法一键回写筛选的维度（避免出现“点得动但过滤不了”的断层）。
- **绝不**在客户端基于截断的 200 条请求列表反算 KPI、分位数或占比。
- **绝不**把没有流式样本的空时间桶绘制为 `0ms` TTFT，必须断开折线或跳过空桶。
- 拖拽框选与点击缩放**绝不**绕过 `maxSeriesPoints`（2000 点）与 `[1s, 24h]` 桶宽护栏。

## Constraints from the repository

- **共享筛选构造**：`Server.requestFilter(r)`（`internal/admin/handlers_stats.go:33`）与 `validateRequestFilters(r)`（`internal/admin/handlers_stats.go:98`）已经统一处理 `entrypoint` glob 优先级阴影排除及 `subagent` / `truncated` / `early` 校验，新增/扩展端点必须复用。
- **失败与早停定义**：必须严格复用 `failedExpr`（`internal/stats/errorsummary.go:47`）以及 `internal/stats/store.go:1540` 现有的 `EarlyFinish` 条件：`subagent = 1 AND status = 200 AND error = '' AND finish_reason = 'stop' AND output_tokens <= 200`（`earlyFinishMaxTokens = 200`），抽取为包级唯一常量 `earlyFinishExpr`。
- **SQLite 约束**：`Store.db` 单连接（`SetMaxOpenConns(1)`）且 SQLite 无原生 `PERCENTILE_CONT`，分位数计算须避免 N+1 分组查询与全表无界内存膨胀。
- **实体 ID 与展示名分离**：`requests` 表存的是实体 ID（`provider` / `route` / `node` / `gateway_key`），`admin` 层须通过 `s.newLabelSet(ctx)` 补齐展示名称。
- **接口约定**：所有管理端路由挂在 `requireAuth` 下；数组字段永不返回 `null`（统一返回 `[]`）。
- **前端约定**：源码文案为中文，英文翻译维护在 `web/src/locales/en-US.ts`；页面容器为 `ListPage`（`maxWidth: 1200`），无 `react-router`，URL 同步需避免跨页面与 Vitest jsdom 用例污染。

## Design

### Backend (`internal/stats`, `internal/admin`)

#### 1. 扩展 `GET /api/stats/series`（`internal/stats/series.go`）

保持 URL 与筛选参数不变，新增可选查询参数 `metric`（`""` | `"traffic"` | `"tokens"` | `"latency"` | `"quality"`，非法值返回 `400`）：

```go
type SeriesPoint struct {
    Bucket          time.Time `json:"bucket"`
    Requests        int64     `json:"requests"`
    Errors          int64     `json:"errors"`
    RetriedRequests int64     `json:"retriedRequests,omitempty"`
    Truncated       int64     `json:"truncated,omitempty"`
    EarlyFinish     int64     `json:"earlyFinish,omitempty"`
    InputTokens     int64     `json:"inputTokens,omitempty"`
    OutputTokens    int64     `json:"outputTokens,omitempty"`
    CachedTokens    int64     `json:"cachedTokens,omitempty"`
    TTFTP50MS       *int64    `json:"ttftP50Ms,omitempty"`
    TTFTP95MS       *int64    `json:"ttftP95Ms,omitempty"`
    TPS             *float64  `json:"tps,omitempty"`
}
```

- **单次 SQL 聚合（计数 + Token + 质量 + TPS）**：
  复用现有桶对齐公式 `((ts - ?) / ?) * ? + ? AS b`，在同一 `GROUP BY b` 中补充：
  - `SUM(CASE WHEN retries > 0 THEN 1 ELSE 0 END)` → `RetriedRequests`
  - `SUM(CASE WHEN truncated != 0 THEN 1 ELSE 0 END)` → `Truncated`
  - `SUM(CASE WHEN ` + `earlyFinishExpr` + ` THEN 1 ELSE 0 END)` → `EarlyFinish`（与 `store.go:1540` 的 `Filter.where()` 100% 同一表达式）
  - `SUM(input_tokens)`、`SUM(output_tokens)`、`SUM(cached_tokens)`
  - 有效吐字速率 `TPS`：累加 `SUM(CASE WHEN stream != 0 AND output_tokens > 0 AND duration_ms > ttft_ms THEN output_tokens ELSE 0 END)` 与对应 `SUM(duration_ms - ttft_ms)`，在 Go 侧求比值 `totalOut / (totalGenMs / 1000.0)`；无有效流式样本时置 `nil`。
- **桶内 TTFT 分位数（仅 `metric=latency` 时按需执行）**：
  ```sql
  SELECT ((ts - ?) / ?) * ? + ? AS b, ttft_ms
  FROM requests
  <where> AND stream != 0 AND ttft_ms > 0
  ORDER BY b, ttft_ms
  ```
  Go 侧逐桶流式收集 `[]int64` 并直接取 `idx = ceil(p * n) - 1` 计算 `TTFTP50MS` / `TTFTP95MS`，无样本的桶保持 `nil`。

#### 2. 新增 `GET /api/stats/breakdown`（`internal/stats/breakdown.go` + `internal/admin/handlers_stats.go`）

用于同时驱动 **L2 `KpiStrip`** 和 **L3 `BreakdownPanel`**，避免前端为同一窗口发出过多并发请求：

- **Query 参数**：
  - 复用 `requestFilter` 全部筛选参数；
  - `groupBy`：白名单严格收敛为与前端 `Filter` 1:1 可点击回写的 7 个维度：`node`（默认）|`provider`|`route`|`client_model`|`gateway_key`|`finish_reason`|`error_class`；非法值返回 `400`。
  - `limit`：默认 `6`，范围 `[1, 50]`。
  - `compare`：可选 `1`，为 `1` 时额外计算紧邻上一等长窗口 `[from-(to-from), from)` 的核心 KPI 用于展示 Delta。

- **数据结构**：
```go
type WindowKPI struct {
    Requests        int64    `json:"requests"`
    Errors          int64    `json:"errors"`
    ErrorRate       float64  `json:"errorRate"`
    RetriedRequests int64    `json:"retriedRequests"`
    TotalAttempts   int64    `json:"totalAttempts"` // COUNT(*) + SUM(retries)
    Truncated       int64    `json:"truncated"`
    EarlyFinish     int64    `json:"earlyFinish"`
    InputTokens     int64    `json:"inputTokens"`
    OutputTokens    int64    `json:"outputTokens"`
    CachedTokens    int64    `json:"cachedTokens"`
    CacheHitRate    float64  `json:"cacheHitRate"` // cachedTokens / inputTokens
    TTFTP50MS       *int64   `json:"ttftP50Ms,omitempty"`
    TTFTP95MS       *int64   `json:"ttftP95Ms,omitempty"`
    TPS             *float64 `json:"tps,omitempty"`
}

type BreakdownItem struct {
    Key             string `json:"key"`
    Label           string `json:"label,omitempty"` // admin 层通过 LabelSet 填充
    Requests        int64  `json:"requests"`
    Errors          int64  `json:"errors"`
    RetriedRequests int64  `json:"retriedRequests"`
    Truncated       int64  `json:"truncated"`
    InputTokens     int64  `json:"inputTokens"`
    OutputTokens    int64  `json:"outputTokens"`
    CachedTokens    int64  `json:"cachedTokens"`
    AvgTTFTMS       *int64 `json:"avgTtftMs,omitempty"` // 单次 GROUP BY 计算，避免 N+1 分组排序
}

type BreakdownResponse struct {
    GroupBy  string          `json:"groupBy"`
    KPI      WindowKPI       `json:"kpi"`
    Previous *WindowKPI      `json:"previous,omitempty"`
    Items    []BreakdownItem `json:"items"`
    Others   *BreakdownItem  `json:"others,omitempty"` // 超出 limit 的剩余聚合（AvgTTFTMS 按样本加权或置 nil）
}
```

- **单次查询避免 N+1**：精确 `TTFTP50MS`/`TTFTP95MS` 仅在 `WindowKPI` 中通过一次有序扫描计算；`BreakdownItem` 在同一条 `GROUP BY` SQL 中顺带计算 `SUM(CASE WHEN stream != 0 AND ttft_ms > 0 THEN ttft_ms ELSE 0 END)` 与 `SUM(CASE WHEN stream != 0 AND ttft_ms > 0 THEN 1 ELSE 0 END)` 得出 `AvgTTFTMS`（`Others` 同样可精确加权聚合，零额外查询）。
- **Label 映射**：`admin` 层在 `groupBy` 为 `node` / `provider` / `route` / `gateway_key` 时调用 `s.newLabelSet(ctx)` 填充 `Label`；未知 `entrypoint` 时与 `handleRequests` 一致返回 `200` + `Items: []`。

---

### Frontend (`web/src`)

#### 1. API 类型与客户端（`web/src/api/types.ts`, `web/src/api/client.ts`）

- 扩展 `SeriesPoint`（向后兼容可选字段），新增 `SessionChartMetric`、`TimeRange`、`BreakdownDimension`（严格 7 枚举）、`WindowKPI`、`BreakdownItem`、`BreakdownResponse`。
- 抽出共享的 `appendRequestFilters(params, q)`（补齐 `finish`、`truncated`、`early`），供 `getRequests`、`getSeries`（含 `metric`）、`getBreakdown` 共用。

#### 2. 图表纯函数层（`web/src/charts/sessionBars.ts`）

- `bucketFor(rangeMs)`：`>= 12h` → `1h`；`<= 15m` → 动态 `10s` / `30s` / `1m`；其余按 `rangeMs / 30` 取整分钟。
- `buildBars(points, from, to, bucket)`：空桶计数字段填 `0`，`ttftP50Ms` / `ttftP95Ms` / `tps` 填 `null`。
- `barStackSegments(bar, metric)`：防脏数据钳位（`cachedTokens <= inputTokens`、`errors + retriedRequests <= requests`）。
- `splitLatencyPaths(bars, pick, maxY, barWidth, height)`：按 `null` 断开连续片段，复用 `balanceLine.ts` 的 `monotonePath`，并识别单点段供组件渲染圆点。
- `indexFromClientX` & `rangeFromBrush`：统一正向/反向拖拽与单击选桶。

#### 3. 趋势图、KPI 与分布组件（`SessionChart.tsx`, `KpiStrip.tsx`, `BreakdownPanel.tsx`）

- **`SessionChart.tsx`**：92px（桌面）/ 72px（移动）内联 SVG；折线加 `vectorEffect="non-scaling-stroke"`；Pointer Events + `setPointerCapture` + `touchAction: 'pan-y'` 实现拖拽框选与单击切换；HTML 浮动 Tooltip 水平钳位在 `[12%, 88%]`。
- **`KpiStrip.tsx`**：桌面 4 列 / 移动 2×2 卡片（请求/错误率 + Delta、TTFT P95/TPS、Token/Cache%、重试放大/截断早停），支持点击错误/截断/早停快捷下钻。
- **`BreakdownPanel.tsx`**：可折叠横向比例条（Top 6 + `Others`），7 个维度全部可点击回写对应 Filter 并高亮当前选中项。

#### 4. 页面重构与 URL 同步（`web/src/pages/Requests.tsx`）

- 主筛选栏保留：时间窗（`15m / 1h / 6h / 24h / 7d`）、`路由`、`提供商`、`节点`、`clientModel`、刷新、捕获；「更多筛选」`Popover` 收纳 `entrypoint`、`gatewayKey`、`subagent`、`finish`、`truncated`、`early`、`errorsOnly`、`capturedOnly`。
- 新增 Active Filter Chips 行与多级 `zoomStack`（「返回上级视图」/「清空全部」）。
- **URL 同步隔离**：抽出 `useRequestUrlSync` 仅读写白名单参数，在页面卸载/切换及 Vitest `beforeEach` 中避免残留污染。
- 并行加载 `getRequests`、`getSeries`、`getBreakdown`、`getAlerts`，单接口失败互不阻塞；非 `latency` 间切换 `metric` 直接复用已加载 `series` 零重拉。

## Edge cases and failure behaviour

- 空窗口 / `from >= to`：各组件显示温和空态，不除零。
- 全为非流式请求或无 `ttft_ms` 样本：`latency` 模式显示「窗口内没有流式延迟样本」，`KpiStrip` 的 TTFT/TPS 显示 `—`。
- 单点非空桶的 `latency` 模式：对长度为 1 的片段渲染 `r=3` `<circle>`。
- 脏数据防御：`barStackSegments` 钳位保证柱高不为负且不超出画布。
- 连续框选导致 `to - from < 1s`：前端钳位至少 `1s` 或跳过提交，避免触发后端 `400`。

## Testing

- **Go**：
  - `internal/stats/series_test.go`：验证扩展标量、`earlyFinishExpr` 与 `Filter{EarlyFinish: true}` 完全一致（含 `output_tokens = 0` 与 `finish_reason = 'stop'`）、`metric=latency` 分位数与空桶 `nil`。
  - `internal/stats/breakdown_test.go`：验证 7 个 `groupBy` 白名单、非法 `groupBy` 报错、Top-N + `Others`（含 `AvgTTFTMS` 加权聚合）、`compare=1` 前置窗口 Delta、`TotalAttempts`。
  - `internal/admin/breakdown_test.go` & `series_test.go`：验证鉴权、`400` 校验、未知 `entrypoint` 返回空数组、Entity ID 到 `Label` 解析。
- **Web**：
  - `sessionBars.test.ts`、`client.test.ts`、`SessionChart.test.tsx`、`KpiStrip.test.tsx`、`BreakdownPanel.test.tsx`、`Requests.dom.test.tsx`（`beforeEach` 重置 `window.history.replaceState(null, '', '/')`）与 `i18n.test.ts`。

## Decisions taken here

- **零改表优先落地 P0**，将 `conversation_id` 留给 Phase 2。
- **严格复用 `store.go:1540` 的 `earlyFinishExpr`**，避免任何统计口径漂移。
- **`groupBy` 白名单严格与前端可回写 Filter 1:1 对齐（7 维度）**，保证所有分布条都能闭环下钻。
- **`BreakdownItem` 采用 `AvgTTFTMS`（单次 SQL 顺带聚合）**，把精确 P50/P95 留在 `WindowKPI` 与 `Series(latency)`，杜绝 SQLite N+1 查询。
- **无图表库依赖**，复用 `balanceLine.ts` 的 `monotonePath` 与内联 SVG + HTML 浮层。

## Left to the builder

- `BreakdownPanel` 切换 `groupBy` 时是否持久化到 `localStorage`。
- `KpiStrip` 中 Delta 涨跌颜色语义（错误率/TTFT 上升标红、Cache 命中率/TPS 上升标绿）。
