# Conversation Observability Phase 2（多轮对话落库、首轮主题提取与上下文膨胀曲线）— Design

Date: 2026-12-12
Repository: `ginuerzh/cuttle`
Status: reviewed
Prerequisite: `docs/superpowers/specs/2026-12-12-session-observability-v2-design.md`
Target Path: `docs/superpowers/specs/2026-12-12-conversation-observability-phase2-design.md`

## Intent

在 Phase 1（Session Observability v2）落地之后，Cuttle 已能从时间序列和维度分布观测单次请求的延迟、缓存与异常，但仍无法回答 Agent 场景下最核心的多轮问题：

- 某次 Claude Code / OpenCode 长对话到底在聊什么主题，总共发起了多少轮（主代理 vs 子代理各几轮）、消耗了多少 Token？
- 上下文（`input_tokens`）是如何在多轮中持续膨胀的，Compaction 在哪一轮触发、把上下文压低了多少？
- 粘性路由在整段对话里是否保持了同一节点，还是中途切节点导致了 Prompt Cache 命中率骤降？

目前 `internal/gateway/session.go` 的 `clientIDFromRequest` 已经能从客户端请求头识别多轮对话与子代理身份并做 SHA-256 脱敏，但仅用于粘性路由选节点，未写入 `requests` 表（当前 `requests.sid` 存的是 `go-gost` 单次转发的 `ro.SID`）；同时仅有哈希 ID 无法辨识会话主题。本设计通过共享身份提取、带内存短路的低开销首轮标题提取与轻量元数据表，打通可读、安全的多轮对话级观测。

## Goals

- **单一身份提取真源（`internal/agent`）**：将 `sessionHeaders`、`subagentHeader` 与 SHA-256 哈希提取逻辑下沉至 `internal/agent/session.go`（`SessionIdentity(h http.Header) (conversationID, agentID string)`），`gateway/session.go` 与 `stats/recorder.go` 共同调用，确保粘性路由与统计落库口径 100% 一致。
- **低开销首轮主题短标题提取（`internal/rewriter/title.go` + `stats.Facts`）**：
  - 在 `Rewriter` 请求方向读取原始请求体，支持 **Anthropic Messages / OpenAI Chat / OpenAI Responses / Gemini** 四类协议解析首条 `user` 消息文本；
  - 剥离 Agent 注入的 XML 噪音块（如 `<system-reminder>`、`<ide_opened_file>`、`<ide_selection>`），单行折叠空白，截断至 `120` rune，并对常见密钥/Token 做基础脱敏；
  - 跳过 `/count_tokens` 与子代理请求（`subagent == true`）；在 `stats.Facts` 维护有界内存短路集合（`seenTitles`，容量 4096）避免第 2..N 轮重复解析数百 KB 的大请求体，且重试时幂等写入（仅为空时写入）；
  - 通过 `config.Stats.ConversationTitle`（camelCase YAML 字段 `conversationTitle`，默认 `true`）允许敏感环境一键关闭。
- **轻量 Schema 扩展与 `conversations` 元数据表**：
  - 通过 `Store.ensureColumns` 为 `requests` 表新增 `conversation_id TEXT NOT NULL DEFAULT ''` 与 `agent_id TEXT NOT NULL DEFAULT ''`，并建索引 `idx_requests_conversation_ts ON requests(conversation_id, ts)`；
  - 新增独立轻量表 `conversations(conversation_id PRIMARY KEY, title, first_ts, updated_at)` 与索引 `idx_conversations_updated_at ON conversations(updated_at)`；在 `Store.Cleanup` 中按 `updated_at < requestsBefore` 做 `O(log N)` 索引范围清理，避免大子查询锁表。
- **多轮会话聚合与完整轮次详情接口**：
  - `GET /api/stats/conversations`：在当前 `Filter` 下按 `conversation_id`（排除空值）聚合多轮对话列表，关联 `conversations.title`，返回轮次数（主/子代理拆分）、活跃跨度、累计 Token、会话级 Cache 命中率、粘性节点数、错误/重试/截断计数与 Compaction 估算次数。
  - `GET /api/stats/conversations/{id}`：默认返回该对话在**整个保留期内的完整轮次时间线**（不受页面 15m/1h 短时间窗截断，确保 `T1` 与 Compaction 判定准确），上限 1000 轮（超限置 `truncatedTurns: true`）；若传入可选 `from`/`to`，仅用于标记每轮是否落入当前时间窗（`inWindow`）供前端高亮。
  - `Filter` 新增 `ConversationID string`（`?conversation=<id>`），让既有 `GET /api/requests`、`GET /api/stats/series`、`GET /api/stats/breakdown` 同样支持锁定单个对话。
- **前端双视角与单对话聚焦态（Prototype 3）**：
  - `Requests.tsx` 列表区新增 `请求` / `对话` 视角切换（`ConversationList.tsx`），卡片主标题优先展示 `title`（截断哈希 ID 作为次级标识，无标题时回退为哈希 ID）；
  - 点击任意对话或在 `RequestDetailDrawer` 点击「查看整段对话」进入**单对话聚焦态**：顶部 Active Chip 锁定对话，趋势区切换为按轮次（`T1..Tn`）排列的上下文 Token 增长柱状图（`ConversationCurve.tsx`）。

## Non-goals

- **不存储原始明文 Session Header 与完整首轮请求体**：`conversation_id` / `agent_id` 始终为 SHA-256 哈希；`conversations.title` 严格限制为脱敏后的单行短摘要（≤120 rune），完整请求正文仍只通过显式开启的 `capture` 规则保存。
- **不对未携带会话头的客户端做启发式聚合**：只聚合显式携带已知会话头的请求；无 `conversation_id` 的请求仍可在「请求」视角查看，并在「对话」视角顶部提示未归属请求数。
- **不做 LLM 自动摘要生成**：标题完全由本地确定性规则从首轮 `user` 文本提取，零额外上游调用与成本。
- **不做跨 168h（`retainRequests`）的长期对话归档表**：`conversations` 生命周期与 `requests` 保持一致。
- **不修改 `go-gost/x` 上游依赖**。

## Anti-goals

- **绝不**在 `gateway/session.go` 与 `stats/recorder.go` 中维护两份独立的会话 Header 白名单或哈希格式。
- **绝不**在 `requests` 表的每一行重复存储标题或请求正文，保持 `requests` 标量表边界。
- **绝不**在 `Store.Cleanup` 中使用 `NOT IN (SELECT DISTINCT ... FROM requests)` 扫大表阻塞单连接 SQLite。
- **绝不**在单对话聚焦态用 15m/1h 短窗口截断早期轮次而把中途轮次误标为 `T1`。
- **绝不**把 `conversation_id = ''` 的无头请求合并成一个“空对话”混入会话榜单。

## Constraints from the repository

- **依赖方向**：`internal/gateway` 与 `internal/stats` 均已导入 `internal/agent`；`internal/rewriter` 通过 `Sink` 接口向 `stats.Facts` 上报单次请求观测事实（`internal/rewriter/rewriter.go:24`），扩展 `Sink` 无循环依赖。
- **原始请求头与请求体可用性**：`clientRequestHeaders(ro)`（`internal/stats/requestcontext.go:52`）保留改写前的客户端请求头；`Rewriter` 在 `meta.Direction == "request"` 时已持有 `original []byte`。
- **粘性路由兼容**：`gateway.clientIDFromRequest` 返回 `"cuttle:" + sha256(session)`（有子代理时追加 `"|agent:" + sha256(agent)`），迁移到 `agent.SessionIdentity` 后返回值须字节级不变。
- **清理方法与配置命名对齐源码**：
  - 清理方法为 `(*Store).Cleanup(ctx, requestsBefore, rollupsBefore, capturesBefore time.Time)`（`internal/stats/store.go:1394`）；
  - 配置结构体为 `config.Stats`（`internal/config/config.go:73`），YAML 字段遵循仓库统一的 **camelCase**：`ConversationTitle *bool \`yaml:"conversationTitle,omitempty" json:"conversationTitle,omitempty"\``，缺省（`nil`）视为 `true`。

## Design

### 1. 共享会话身份提取（`internal/agent/session.go`）

从 `internal/gateway/session.go` 迁移 Header 列表与 SHA-256 逻辑至 `internal/agent/session.go`：

```go
package agent

func SessionIdentity(h http.Header) (conversationID, agentID string)
```

- `internal/gateway/session.go` 的 `clientIDFromRequest` 调用 `agent.SessionIdentity(req.Header)` 并保持原有 `"cuttle:" + conv`（+ `"|agent:" + ag`）格式不变。
- `internal/stats/recorder.go` 在 `Record` 中调用 `req.ConversationID, req.AgentID = agent.SessionIdentity(headers)`。

### 2. 低开销首轮主题短标题提取（`internal/rewriter/title.go` + `stats.Facts`）

在 `internal/rewriter/title.go` 新增纯函数 `extractConversationTitle(uri string, body []byte) string`：

1. **跳过非对话端点**：若 `isCountTokensURI(uri)` 或 `len(body) == 0`，直接返回 `""`。
2. **多协议首条 `user` 文本抽取**：
   - Anthropic Messages / OpenAI Chat（`messages[]` 第一条 `role == "user"`，兼容 `string` 与 `[{type:"text", text}]`）；
   - OpenAI Responses API（`input` 字符串或消息数组首条 `role == "user"`）；
   - Gemini（`contents[]` 首条 `role == "user"` 或省略 `role` 首项的 `parts[].text`）。
3. **Agent XML 噪音清洗**：剥离 `<system-reminder>`、`<ide_opened_file>`、`<ide_selection>`、`<command-name>`、`<command-message>`、`<local-command-stdout>` 等注入块；前面文本块清洗后为空则落到下一段非空文本块。
4. **脱敏与规范化**：将 `sk-...`、`Bearer ...`、`gh[pousr]_...`、`AIza...` 替换为 `[REDACTED]`；折叠空白为单空格；按 UTF-8 rune 截断至 `120` 字符并追加 `…`。
5. **配置门控、短路缓存与重试幂等**：
   - `rewriter.Options` 增加 `ConversationTitle bool`（由 `cfg.Stats.ConversationTitleValue()` 注入，默认 `true`）；
   - `stats.Facts` 提供 `HasConversationTitle(sid string) bool` 与幂等写入 `AddConversationTitle(sid, title string)`（仅在 `fact.ConversationTitle == ""` 时写入，避免上游重试重复解析），同时维护一个有界 4096 项的内存集合 `titledConversations`（由 `Recorder` 在首次成功落库非空标题后记入，当 `Rewriter` 能拿到已标记会话或跳过大 `messages` 后续轮次时避免重复 `json.Unmarshal`）；
   - `Recorder.Record` 取出 `fact.ConversationTitle`，仅在 `!req.Subagent` 时挂到 `req.ConversationTitle`。

### 3. 存储与查询层（`internal/stats`）

#### Schema 与 `Store.Insert` / `Store.Cleanup`（`internal/stats/store.go`）
- `migrate` 新增建表与索引：
  ```sql
  CREATE TABLE IF NOT EXISTS conversations (
      conversation_id TEXT PRIMARY KEY,
      title           TEXT NOT NULL DEFAULT '',
      first_ts        INTEGER NOT NULL,
      updated_at      INTEGER NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_conversations_updated_at ON conversations(updated_at);
  ```
- `ensureColumns("requests", ...)` 增加 `conversation_id`、`agent_id`，并建 `idx_requests_conversation_ts ON requests(conversation_id, ts)`。
- `Store.Insert` 事务内：只要 `r.ConversationID != ""` 即执行轻量 upsert，确保每轮都推进 `updated_at`，且 `title` 仅在 `!r.Subagent && r.ConversationTitle != ""` 且现有 `title == ''` 时写入一次：
  ```sql
  INSERT INTO conversations (conversation_id, title, first_ts, updated_at)
  VALUES (?, ?, ?, ?)
  ON CONFLICT(conversation_id) DO UPDATE SET
      title = CASE WHEN conversations.title = '' AND excluded.title != '' THEN excluded.title ELSE conversations.title END,
      first_ts = MIN(conversations.first_ts, excluded.first_ts),
      updated_at = MAX(conversations.updated_at, excluded.updated_at)
  ```
- `Store.Cleanup`（`internal/stats/store.go:1394`）：在删除过期 `requests` 后执行 `O(log N)` 索引范围删除：
  ```sql
  DELETE FROM conversations WHERE updated_at < ?
  ```
  传入 `requestsBefore.UnixMilli()`。

#### 会话列表与详情聚合（`internal/stats/conversations.go`）

- `Conversations(ctx, f, sortBy, limit, offset)`：过滤 `conversation_id != ''` 并复用 `f.where()`，`LEFT JOIN conversations c ON c.conversation_id = r.conversation_id` 取回 `Title`；同步统计 `UngroupedCount`。
- `ConversationDetail(ctx, id, windowFrom, windowTo)`：
  - **全保留期完整轮次查询**：按 `WHERE conversation_id = ? ORDER BY ts ASC LIMIT 1001` 拉取该对话的全部保留轮次（不被页面 15m/1h 窗口截断，防止中途轮次被误编为 `T1` 或破坏 Compaction 判定）；超过 1000 轮截断并置 `TruncatedTurns = true`。
  - 若传入非零 `windowFrom`/`windowTo`，仅在每轮 `ConversationTurn` 上设置 `InWindow bool`（`ts >= from && ts < to`）供前端在曲线上高亮当前窗口命中的轮次。
  - **Compaction 启发式（仅主代理轮次 `subagent == false`）**：前一主代理轮次 `prevInput >= 20_000` 且当前主代理轮次 `inputTokens > 0 && inputTokens <= prevInput * 0.6` 时置 `CompactionDrop = true`。

### 4. Admin HTTP 接口（`internal/admin/handlers_stats.go`, `server.go`）

- `requestFilter(r)` 新增读取 `?conversation=` → `f.ConversationID`。
- 新增路由（均在 `requireAuth` 下）：
  - `GET /api/stats/conversations?from&to&sort=last_ts|input_tokens|turns|errors&limit=50&offset=0&<filters>`
  - `GET /api/stats/conversations/{id}?from&to`（未知 ID 返回 `404`；`from`/`to` 仅作 `inWindow` 标记而不截断轮次；`admin` 层用 `s.newLabelSet(ctx)` 补齐 `nodeName`/`providerName`）。
- `requestView` 透出 `conversationId`（`omitempty`），`GET /api/requests/{id}` 顺带返回 `conversationTitle` 供 `RequestDetailDrawer` 展示。

### 5. Frontend（`web/src`）

- **`web/src/charts/conversationCurve.ts`** & **`ConversationCurve.tsx`**（纯内联 SVG，96px 高）：按 `T1..Tn` 渲染堆叠柱（`Cached Input` + 主/子代理 `Uncached`），标出 Compaction「压缩」徽标，对 `inWindow === false` 的历史轮次可略降透明度以区分当前窗口；点击柱子直接打开 `RequestDetailDrawer`。
- **`web/src/components/ConversationList.tsx`**：卡片主标题优先展示 `title`（次级展示截断哈希 ID `9f3a…c82e` 与客户端标签），无标题时回退为 `对话 9f3a…c82e`；`ungroupedCount > 0` 时顶部显示温和提示。
- **`web/src/pages/Requests.tsx` & `RequestDetail.tsx`**：L4 增加 `请求` / `对话` 切换；单对话聚焦态锁定 `?conversation=<id>`（URL 参数同步同样遵守 jsdom `beforeEach` 重置隔离）；`RequestDetailDrawer` 展示 `conversationTitle` + 「查看整段对话」按钮。

## Edge cases and failure behaviour

- **历史旧数据或关闭 `stats.conversationTitle`**：`conversations` 表无对应记录时 `LEFT JOIN` 返回空串，前端优雅回退展示截断哈希 ID。
- **跨短时间窗的长对话**：点进详情后仍展示完整 `T1..Tn` 与准确的 Compaction 位置，不会被 15m 窗口截断。
- **第一轮全是 `<system-reminder>` 或纯图片消息**：清洗后为空串时不写脏标题，等待后续主代理首条有效文本补齐。
- **超长对话（>1000 轮）**：后端截断前 1000 轮并置 `truncatedTurns = true`，前端提示「仅展示前 1000 轮」。

## Testing

- **Go**：
  - `internal/agent/session_test.go` & `internal/gateway/session_test.go` / `sticky_test.go`；
  - `internal/rewriter/title_test.go`（4 协议、XML 噪音剥离、密钥脱敏、120 rune 截断、`/count_tokens` 跳过、重试幂等）；
  - `internal/config/config_test.go`（`config.Stats.ConversationTitle` camelCase YAML 解析与默认 `true`）；
  - `internal/stats/conversations_test.go`（`conversations` 表 + `idx_conversations_updated_at`、`Store.Cleanup` 索引清理、主/子代理与 Compaction、完整保留期查询与 `inWindow` 标记、1000 轮截断）；
  - `internal/admin/conversations_test.go`（鉴权、`400`/`404`、`title` 透出、`?conversation=` 联动筛选）。
- **Web**：
  - `conversationCurve.test.ts`、`ConversationCurve.test.tsx`、`ConversationList.test.tsx`、`Requests.dom.test.tsx`（含 `beforeEach` 重置 URL）、`RequestDetail.dom.test.tsx`、`i18n.test.ts`。

## Decisions taken here

- **身份提取下沉至 `internal/agent`**，零侵入 `go-gost/x`。
- **独立 `conversations` 元数据表 + `updated_at` 索引清理**，兼顾 `requests` 标量边界与单连接 SQLite 性能。
- **单对话详情默认返回保留期内完整轮次**，彻底避免短时间窗截断导致 `T1` 错位和 Compaction 漏报。
- **`config.Stats` 保持仓库 camelCase 规范**（`conversationTitle`），默认开启、强制脱敏截断。

## Left to the builder

- `ConversationList` 排序下拉默认项（推荐默认 `last_ts` 倒序）。
- `Settings.tsx` 是否同步暴露 `stats.conversationTitle` 开关。
