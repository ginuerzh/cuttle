# Tool Audit Views（工具链终端视图 + 完整性结论横幅）— Design

Date: 2026-12-18
Repository: `ginuerzh/cuttle`
Status: approved
Target Path: `docs/superpowers/specs/2026-12-18-tool-audit-views-design.md`
Depends on: `2026-12-18-tool-audit-extraction-design.md`（phase 1，已合并 `e455e086`）

## Intent

在会话窗口里把 phase 1 落库的工具调用链呈现出来：会话级 `对话 | 工具链` 切换，工具链用终端风格列出每个 call 的参数与结果，并在顶部给出**可判读的完整性结论**（`complete` / `gapped` / `unknown`），把“看不到结果”的原因说清楚，而不是假装完整。

Phase 1 已经落库 `request_tool_calls`（与 capture 解耦，默认开启、随 `retainRequests` 保留 168h）和六项请求审计列；`request_captures` 的 `capture_origin`/`sse_retention` 只表示原始抓取证据，且 phase 1 没有做全量 SSE 留存（`sse_retention` 只有 `first_last` 或空），`capture.mode` 默认 `off`。因此完整性判定**以工具审计证据为准**，capture 只作为“原始证据可用性”的次要说明。

## Goals

- **每请求审计状态**：新增 additive 列 `requests.tool_audit_state`，取值 `""`（旧行/未知）| `ok`（提取通道执行）| `off`（`stats.toolAudit=false`）| `skipped`（count_tokens 等跳过项）| `unavailable`（请求未经过 rewriter 审计通道，如零节点草稿入口/prenode 失败）。用于区分“审计过但没有工具调用”和“根本没审计/旧数据”。
- **工具调用来源**：新增 additive 列 `request_tool_calls.source`，取值 `""`（旧行）| `response`（响应侧直接提取）| `request`（下一轮请求历史回收）。用于首见轮次归属与流式尾调用缺口判定。
- **Gemini 启发式行去重**：读时把响应侧 `gemini:resp:<name>:<n>` 与紧接着下一轮请求侧同 `toolName+arguments` 的 `gemini:<hash>:<n>` 合并为一条（结果取自请求侧行），解决 phase 1 遗留的 Gemini 尾调用重复。
- **会话完整性判定（读时计算）**：`complete | gapped | unknown` + 具体 gap 列表 + caveat 列表；规则见 §Design 3，旧行永不判 `complete`。
- **API**：`GET /api/stats/tool-calls?conversation=<id>` 在原有 `{calls, truncatedCalls}` 上增量返回 `completeness` 与 `evidence`；`?request=<id>` 响应不带这两项。`calls` 元素增加 `source` 和计算出的来源轮次字段（`originTurn` 等）。
- **会话窗口工具链视图**：会话 focus 模式下增加 `Segmented`：`对话 | 工具链`（默认 `对话`）。工具链按 agent 线程分组（主线程 / 子代理），终端风格等宽展示每次调用的参数、结果、错误/截断/启发式/无结果标记，可点击轮次打开现有请求详情抽屉。
- **完整性横幅**：顶部 Alert 显示 verdict、缺口列表（逐项可跳转到对应轮次）、caveat 与 capture 证据可用性摘要。
- **请求详情小补齐**：`RequestCapture` 类型与详情页展示 `captureOrigin`/`sseRetention` 标记（phase 1 已有 JSON 字段）。

## Non-goals

- 不做完整对话“消息气泡/transcript”视图（聊天记录归一化留到后续；本 phase 只做工具链投影）。
- 不做全量 SSE 留存（`sse_retention=full` 不实现），不改 `x`/`core`/`llm-api-converter`。
- 不新增 capture mode；不改 `capture.remain`/gating/保留期语义。
- 不做服务端 hash 重算校验（`first_last` 下无法验证整条 SSE）。
- 不修改 phase 1 已落库的 `toolAudit` 提取协议规则（除新增 `source`/状态标记与读时 Gemini 合并）。
- 不做新的工具调用写入接口或回填历史行。

## Anti-goals

- **绝不**把旧行（`tool_audit_state=""`）或 capture 默认关闭的会话判成 `complete`。
- **绝不**为了显示“成功”而推断缺失的结果：没有 `result_request_id` 的 call 一律显示“未记录结果”，`is_error` 只来自协议显式字段。
- **绝不**把疑似重复的 Gemini 行静默丢掉而不说明（合并后保留 `pairing=heuristic` caveat；未匹配的行原样保留）。
- **绝不**在列表页/对话列表轮询里额外加载工具链（只在进入工具链模式时拉取）。
- **绝不**改坏 phase 1 的 `?request=` 响应形状与现有 admin 鉴权/503/400 行为。
- **绝不**在请求转发热路径新增可失败 IO；`tool_audit_state`/`source` 只是已有事实对象的字段，写入失败仍只记日志（沿用 phase 1）。

## Approaches considered（已选 A）

2026-12-18 与维护者确认：

- **A（选定）工具审计证据为准**：新增每请求审计状态与来源列，verdict 由工具审计证据计算；capture 标记仅作次要证据摘要。
- **B capture 证据为准**：沿用早期记录的 `capture_origin`/`sse_retention`/hash 公式；但 phase 1 无 `full` 留存且默认 `capture.mode=off`，几乎所有会话都会是 gapped/unknown，且工具行实际不依赖 capture，故弃用。
- **C 不做 verdict**：只显示行内标记（截断/无结果/heuristic）；信息量不足，弃用。

## Constraints from the repository

- 仓库分层：工具行与审计列在 `internal/stats`；提取/状态标记在 `internal/rewriter`；只读 API 在 `internal/admin`；控制台在 `web/`（React + antd + vitest）。
- **读时计算**：verdict/evidence 不入库、不缓存，随 `GET /api/stats/tool-calls?conversation=` 现场计算；避免多条写入路径改判定逻辑。
- **迁移只做加法**：`ensureColumns` 增加 `requests.tool_audit_state`、`request_tool_calls.source`；旧行默认空串。不改已有列语义。
- **`request_tool_calls` 保留期跟随 `requests`**；`request_captures` 只有 24h，evidence 里“缺失”必须包含过期/未开启，不声称是审计缺口。
- **阈值**：会话轮次上限沿用 `maxConversationTurns=1000`（`ConversationDetail` 的 `ORDER BY ts ASC, seq ASC LIMIT 1000`，超出置 `truncatedTurns`）；工具行查询默认 limit 100、最大 1000，超限 `truncatedCalls=true`。前端请求 `limit=1000`。
- **轮次/线程归属**：`ConversationTurn` 有 `agentId`（仅 Claude Code subagent header 有值）与 `subagent` 布尔（所有客户端标记）。线程键 = `agentId != ""` ⇒ `agent:<agentId>`；否则 `subagent` ⇒ `subagent`；否则 `main`。
- **API 兼容**：phase 1 已有 handler 测试解码 `calls` 为 `[]stats.ToolCall`；新增字段必须 additive 且键名保持不变，`calls` 永远数组不能为 `null`。
- **i18n**：所有新 UI 文案走 `t()` 中文源键，并在 `web/src/locales/en-US.ts` 补英文；不加新依赖。
- **测试约定**：web 用 vitest（组件可用 `renderToStaticMarkup` 做 SSR 断言；交互用 jsdom + mocked `api/client`）；Go 各包 `GOWORK=off go test`。

## Design

### 1. 数据模型增量

**`requests.tool_audit_state TEXT NOT NULL DEFAULT ''`**

`stats.Request` 新增 `ToolAuditState string`（`json:"-"`），`Insert`/`Get`/`Query`/`scanRequests` 读写；`ensureColumns` 加列。

`internal/rewriter`：

- `Sink` 新增 `AddToolAuditState(sid, state string)`；`Facts` 新增 `Fact.ToolAuditState`，合并按优先级 `ok > skipped > off > ""`（重试同 sid 时幂等）。
- `Rewrite` 请求方向、`Sink != nil` 时总是上报状态：
  - `isCountTokensURI(meta.URI)` ⇒ `skipped`
  - 非 count_tokens 且 `opts.ToolAudit` ⇒ `ok`（即使提取结果为零也上报）
  - 非 count_tokens 且 `!opts.ToolAudit` ⇒ `off`
- 响应方向不上报状态。状态上报不依赖 `opts.ToolAudit`（`off` 本身需要被记录）。
- `Recorder`：`r.facts.Take(ro.SID)` 若未取到 fact 或 `fact.ToolAuditState == ""`（请求没经过任何 node rewriter，例如失败在选节点之前、零节点草稿入口），写入 `unavailable`；拿到的状态原样写入，旧行保持 `""`（迁移默认值）。`Recorder` 把 `fact.ToolAuditState` 写入 `req.ToolAuditState`；`admin.requestView.withAudit()` 额外透出 `auditState`（详情），`ConversationTurn` 新增 `auditState`（列表轮次/工具链归属都要用）。

常量建议：
```go
const (
    ToolAuditStateUnknown     = ""
    ToolAuditStateOK          = "ok"
    ToolAuditStateOff         = "off"
    ToolAuditStateSkipped     = "skipped"
    ToolAuditStateUnavailable = "unavailable"
)
```

**`request_tool_calls.source TEXT NOT NULL DEFAULT ''`**

`stats.ToolCall` 新增 `Source string \`json:"source,omitempty"\``。`PutToolCalls` INSERT 写入；`ON CONFLICT` 保持首见值（不能覆盖已存的 `response`）。`buildToolCallRows`：来自 `fact.ToolCalls` 的行按 `c.FromResponse` 填 `response`/`request`；result-only 行填 `request`。旧行空串。

### 2. 读时 Gemini 启发式去重

在会话工具链读模型内（解析出 turns 之后）执行纯函数去重：

- 只在同一 `conversation_id`、`pairing == "heuristic"` 且存在后续请求侧行时合并。
- 响应侧行判定：`source == "response"`，或 **`source == ""`（phase 1 旧行）且 callID 前缀 `gemini:resp:`**（旧行 `source` 为空，但全量 phase 1 数据都靠这种前缀配对，去重必须对旧数据生效）。
- 匹配条件：候选行 `pairing == "heuristic"`、非响应侧行（`source == "request"` 或 `source == ""`，且 callID 不是 `gemini:resp:`/`gemini:orphan:` 前缀）、`toolName` 与 `arguments` 完全相同，且候选行的首见轮次是响应行所在轮次在同一 agent 线程中的**紧邻下一非 skipped 轮**。多个相同调用按时间顺序 FIFO 一一匹配，已匹配候选不再复用。
- 合并结果：保留响应侧行（它的 ts/requestId 是实际产生轮次），把候选行的 `result`/`resultTruncated`/`resultRequestId`/`isError` 填入（若响应侧还没有结果）；丢弃候选行。若响应侧已有结果则不覆盖（极少数情况先有响应侧非流式结果再有历史）。未匹配的响应侧行保留为尾调用（无结果）。
- 合并后仍保留 `pairing=heuristic`，并在 verdict caveats 记 `heuristic_pairing`。

### 3. 会话完整性读模型

Stats 层新增 `Store.ToolAuditConversation(ctx, conversationID string, limit int) (*ConversationToolAudit, error)` 与纯计算函数（便于单测）。查询：

- turns：`SELECT request_id, ts, subagent, agent_id, finish_reason, audit_state FROM requests WHERE conversation_id=? ORDER BY ts ASC, seq ASC LIMIT maxConversationTurns+1`，同 `ConversationDetail` 一样取前 1000 轮，超 1000 置 `truncatedTurns=true`。
- capture 证据：同一查询 `LEFT JOIN request_captures c ON c.request_id = requests.request_id`，取 `has_body`、`capture_origin`、`sse_retention`、`truncated_fields`（非空即计截断），用于 `evidence` 计数。
- tool calls：`ToolCallsByConversation(ctx, conversationID, limit)`（含 `truncatedCalls`）。

**Turn 预处理**

- **轮次编号沿用 `ConversationDetail` 的编号**（对会话所有请求行从 1 连续编号，`skipped` 也占号），保证 `对话` 与 `工具链` 两个视图里的 `T<n>` 一致；`turn`/`originTurn`/gap 的 `turn` 都用这个编号。
- `skipped` 状态的轮次不参与 verdict/evidence/tool 线程（count_tokens 不是工具链的一轮，但保留原编号）；其余保留（含 `ok` / `off` / `unavailable` / `""`）。
- 线程键见 Constraints；同一线程内按 `turn` 升序。
- 每轮 `auditState`：`ok` / `off` / `unavailable` / `""`（legacy）。

**调用归属（`ToolChainCall` 输出字段）**

- `source == "response"`：`originTurn = turn(requestId)`，`originRequestId = requestId`，agent 取该轮。
- `source == "request"`（以及 `source == ""` 旧行按同一规则）：`originTurn = 同线程中该轮之前的紧邻一轮`（跳过 skipped）；若无前轮 ⇒ `originUnknown=true`，`originTurn=0`、`originRequestId=""`，线程退回按 `requestId` 所在轮。
- `requestId` 不在取到的轮次窗口内（会话 >1000 轮只取前 1000 轮，或行已过期）：`originUnknown=true`、`originTurn=0`、`originRequestId=""`；线程键退回 `agent:<toolCall.AgentID>`（非空时），否则归入独立的 `unknown` 线程（`来源未知`），不硬塞进主对话。
- `originAgentId` / `originSubagent` 取归属轮的 `agentId`/`subagent`；若来源未知则取 `requestId` 所在轮的（若存在），否则留空（未知线程）。
- **孤立 result-only 行**（`buildToolCallRows` 故意产出的无 name 行，如 `gemini:orphan:*` 或找不到 call 的结果）：保留在 `calls` 里，输出 `orphan: true`；不参与 `missing_result`/`tail_call_missing`/Gemini 去重，只产生 gap `orphan_result`；线程归属按 `requestId` 所在轮（无则 `unknown`）。

**Gaps（每条含 `kind`，及可用的 `turn`/`requestId`/`callId`）**

| kind | 触发条件 |
|---|---|
| `truncated_turns` | 会话超过 1000 轮（`truncatedTurns`） |
| `truncated_calls` | 工具行查询超过 limit（`truncatedCalls`） |
| `legacy` | 轮次 `auditState == ""`（旧数据/未记录审计状态） |
| `audit_off` | 轮次 `auditState == "off"` |
| `audit_unavailable` | 轮次 `auditState == "unavailable"`（请求未经过 rewriter 审计通道，如 prenode 失败/零节点草稿） |
| `arguments_truncated` | 调用 `argumentsTruncated` |
| `result_truncated` | 调用 `resultTruncated` |
| `orphan_result` | 孤立 result-only 行（无对应 call） |
| `missing_result` | 调用无 `resultRequestId`，且其有效归属轮（`originTurn`；未知时用首见轮）在线程中还有后续轮次 |
| `tail_call_missing` | **仅当线程最后一轮 `auditState == "ok"`** 且 `finishReason == "tool_calls"`，且该轮没有任何 `toolName != ""` 且 `requestId == 该轮 requestId` 的调用行（Anthropic/Chat 流式尾调用无法组装；非流式漏提取同理；旧行/source="" 只要首见轮是该轮也算已有响应侧记录） |

说明：`missing_result` 在线程最后一轮产生/首见的无结果调用不算 gap（尚未有下一轮，属正常待定）；UI 仍显示“未记录结果”。中间轮若 `finish_reason=tool_calls` 但下一轮请求存在，则默认由下一轮请求历史回收，不额外判 gap（无法区分客户端主动取消）。`tail_call_missing` 不适用于 `off`/`unavailable`/legacy 轮次（未审计时缺行是预期的，不额外伪报“漏组装”）。

**Caveats（不降级 verdict，只提示）**

- `heuristic_pairing`：存在 `pairing == "heuristic"` 的调用。
- `unknown_origin`：存在 `originUnknown` 的调用（无法映射到前一轮，可能是保留窗外历史）。

**Verdict 规则**

1. 若无任何可审计轮次（空会话/仅 skipped）⇒ `unknown`。
2. 若可审计轮次**全部**为 `""`（legacy）⇒ `unknown`（仍列出 `legacy` gaps；永不判 complete）。
3. 没有 `ok` 轮次但含 legacy ⇒ `unknown`。
4. 存在 `ok` 轮次：`gaps` 非空 ⇒ `gapped`；为空 ⇒ `complete`。
5. 没有 `ok` 轮次且不含 legacy（全 `off`/`unavailable`）⇒ `gapped`（带对应 gaps）。
6. `caveats` 不影响 verdict（`complete` 可以与 `heuristic_pairing` 并存，横幅同时显示提示）。

Precedence 总结：`unknown`（无审计轮次 / 全 legacy / 无 `ok` 且含 legacy）> `gapped`（任一 gap 或全 `off`/`unavailable`）> `complete`。

**Evidence（capture 可用性，独立计数、可重叠）**

```go
type ToolAuditEvidence struct {
    Turns        int `json:"turns"`        // 可审计轮次（排除 skipped）
    Captured     int `json:"captured"`     // 有 request_captures 行
    BodyCaptured int `json:"bodyCaptured"` // 有 capture 且 has_body
    HeaderOnly   int `json:"headerOnly"`   // 有 capture 且 !has_body
    Missing      int `json:"missing"`      // 无 capture 行（未开启/过期/未命中）
    Legacy       int `json:"legacy"`       // 有 capture 行但 capture_origin == ""
    SSEFirstLast int `json:"sseFirstLast"` // sse_retention == "first_last"
    Truncated    int `json:"truncated"`    // truncated_fields 非空
}
```

### 4. API 形状

`GET /api/stats/tool-calls?conversation=<id>&limit=`（鉴权/503/400/limit 夹取逻辑不变）：

```json
{
  "calls": [{
    "callId": "...", "requestId": "...", "conversationId": "...", "agentId": "...",
    "toolName": "Bash", "arguments": "...", "argumentsTruncated": false,
    "result": "...", "resultTruncated": false, "resultRequestId": "...",
    "isError": false, "pairing": "heuristic", "source": "response", "ts": "...",
    "originTurn": 3, "originRequestId": "...", "originAgentId": "...",
    "originSubagent": false, "originUnknown": false
  }],
  "truncatedCalls": false,
  "completeness": {
    "verdict": "gapped",
    "gaps": [{"kind": "legacy", "turn": 1, "requestId": "r1"}],
    "caveats": ["heuristic_pairing"]
  },
  "evidence": {
    "turns": 12, "captured": 5, "bodyCaptured": 4, "headerOnly": 1,
    "missing": 7, "legacy": 0, "sseFirstLast": 3, "truncated": 1
  }
}
```

- `limit` 语义保持：缺省 100、非法/≤0 取 100、>1000 夹到 1000。
- `?request=<id>` 响应仍为 `{calls, truncatedCalls}`，不返回 `completeness`/`evidence`；`calls` 元素为同一 `ToolChainCall` 形状（计算字段缺省为空，`source` 保留）。
- 未知 conversation id（无请求行）⇒ 200，`calls: []`、`truncatedCalls: false`、`completeness: {verdict:"unknown", gaps:[]}`、`evidence` 全 0。
- `gaps`、`calls` 永远数组（非 null）；`gaps` 按轮次/调用顺序输出。

建议类型（`internal/stats`）：
```go
type ToolChainCall struct {
    ToolCall
    OriginTurn      int    `json:"originTurn,omitempty"`
    OriginRequestID string `json:"originRequestId,omitempty"`
    OriginAgentID   string `json:"originAgentId,omitempty"`
    OriginSubagent  bool   `json:"originSubagent,omitempty"`
    OriginUnknown   bool   `json:"originUnknown,omitempty"`
    Orphan          bool   `json:"orphan,omitempty"`
}
type ToolAuditGap struct {
    Kind      string `json:"kind"`
    Turn      int    `json:"turn,omitempty"`
    RequestID string `json:"requestId,omitempty"`
    CallID    string `json:"callId,omitempty"`
}
type ToolAuditCompleteness struct {
    Verdict string         `json:"verdict"`
    Gaps    []ToolAuditGap `json:"gaps"`
    Caveats []string       `json:"caveats,omitempty"`
}
type ConversationToolAudit struct {
    Calls          []ToolChainCall      `json:"calls"`
    TruncatedCalls bool                 `json:"truncatedCalls"`
    Completeness   ToolAuditCompleteness `json:"completeness"`
    Evidence       ToolAuditEvidence    `json:"evidence"`
}
```

### 5. 会话窗口工具链视图（Web）

- **入口/状态**：会话 focus 模式（`Requests.tsx` 的 `conversationId` 分支）在标题行加 `Segmented`，选项 `对话`（默认，高亮 `t('工具链')` 对应）与 `工具链`。切换为纯组件 state，不写 URL（沿用现有 focus 状态）；切回 `对话` 不丢失工具链数据可选。
- **加载**：进入 `工具链` 模式时调用新 client 方法 `getToolCalls(conversationId, 1000)`（`GET /api/stats/tool-calls?conversation=...&limit=1000`）；在 `conversationId` 变化或切到工具链时拉取；同对话轮询 tick 可刷新（沿用 focus 页现有 `tick` 节奏，或仅在切 tab/切对话时拉取——实现取简单一致者，失败显示错误与重试按钮）。切换中/加载中显示现有 loading 文案；无数据空状态。
- **完整性横幅**（`ToolChainView` 顶部，复用 `Alert`）：
  - `complete`：success；标题 `工具链完整`；caveats 存在时附一行提示。
  - `gapped`：warning；标题 `工具链不完整` + 缺口条数；逐个 gap 显示可读标签（如 `第 T3 轮：旧数据（审计状态未知）`、`第 T5 轮：工具参数被截断`、`T7/Bash：未记录结果`、`尾轮存在未组装工具调用` 等），带 `requestId`/`turn` 的条目可点击打开该轮请求详情抽屉（复用 `turnToRequestRow` + 现有 `selected` 机制）。
  - `unknown`：default/info；标题 `完整性未知`，说明旧数据或未审计（`audit_off` 时提示审计已关闭）。
  - caveats：`Gemini 配对为启发式（N 条）`、`N 条调用无法归属到前一轮`。
  - 证据摘要：`原始捕获：正文 X / 仅头部 Y / 缺失 Z / 旧行 L / 仅首尾 SSE S / 截断 T（共 N 轮）`，作为次要小字；capture 关闭/缺失不影响 verdict 展示。
- **工具链列表**（终端风格，等宽字体）：
  - 按 agent 线程分组：主线程（`main`）在前，子代理线程按首次出现时间排序，最后是 `unknown`（`来源未知`）组；标题分别 `主对话` / `子代理`（有 `originAgentId` 时显示短 id）/ `来源未知`。
  - 每线程内按 `originTurn`（缺省首见轮 `requestId` 对应轮）升序、再 `ts` 排序。
  - 每个 call 渲染一块：
    - 头部：`$ toolName`，轮次标签 `T<originTurn>`（未知来源时用首见轮并加 `来源未知` 提示）；如果结果轮与调用轮不同显示 `→ T<resultTurn>`；标记 `错误`（`isError`，红色）、`参数截断`/`结果截断`、`启发式配对`、`未记录结果`（无 `resultRequestId`）。
    - 参数块：原始文本（空参数不渲染块）；等宽 `<pre>`，自动换行；超过 6 行或 400 字符时默认折叠，带展开/收起按钮；单行短参数直接显示。
    - 结果块：原始文本，同样折叠规则；无结果时显示 `未记录结果` 占位（不推断成功/失败）；被截断时附 `已截断（上限 8 KiB）` 提示。
    - 孤立行（`orphan: true`）：头部显示 `未知工具调用`（不渲染 `$ toolName`），仅显示结果块与 `孤立结果` 标签。
    - 点击轮次标签/请求 id 打开该轮 `RequestDetailDrawer`（仅当 `requestId` 在 `convDetail.turnsList` 中可映射到 `RequestRow`，否则只显示不可点文本）。
  - `truncatedCalls` 时列表底部提示 `工具调用超过上限，仅显示前 N 条`（横幅 gap 也会提示）。
  - 空状态：`暂无工具调用记录`。
- **请求详情小补齐**：`RequestCapture` TS 类型补 `captureOrigin?: string`、`sseRetention?: string`；`RequestDetail` 在 capture 区域以小字/Tag 展示（存在时）。不做 verdict 计算。

### 6. i18n

所有新文案以中文为源键（如 `工具链`、`完整性未知`、`未记录结果`、`启发式配对`、`工具链完整`、`工具链不完整`、`原始捕获`、`主对话`、`来源未知` 等），并在 `web/src/locales/en-US.ts` 提供对应英文；测试断言关键键的 `translateFor('en-US', ...)`。

### 7. 文件结构（建议）

- Modify/Create Go:
  - `internal/stats/store.go`：迁移列 `tool_audit_state`、`source`；`Request.ToolAuditState`、`scanRequests`、`Insert/Get`。
  - `internal/stats/toolcalls.go`：`ToolCall.Source`、upsert 保留 source。
  - `internal/stats/recorder.go` / `recorder_toolaudit.go`：写状态与 source。
  - `internal/stats/facts.go`：`AddToolAuditState` + 状态合并。
  - `internal/stats/audit.go`（新）：类型、纯计算（归属、Gemini 去重、gap/caveat/verdict、evidence）、`Store.ToolAuditConversation` 查询。
  - `internal/rewriter/rewriter.go`：上报审计状态；`rewriter_test.go` sink stub。
  - `internal/stats/conversations.go`：`ConversationTurn.AuditState` 及查询列。
  - `internal/admin/handlers_toolcalls.go`：响应扩展；`labels.go`/`withAudit` `auditState`。
  - `docs/reference.md`：记录新列、响应字段与 verdict 语义。
- Web:
  - `web/src/api/types.ts`：`ToolCall`、`ToolCallResponse`、`ToolAuditCompleteness/Gap/Evidence`、`RequestCapture` 新字段、`ConversationTurn.auditState`。
  - `web/src/api/client.ts`：`getToolCalls(conversationId, limit?)`。
  - `web/src/components/ToolChain.tsx`（新）：横幅 + 线程分组 + 调用块；可导出纯函数便于测试。
  - `web/src/pages/Requests.tsx`：focus 模式 `Segmented`、拉取与状态、点击轮次打开抽屉。
  - `web/src/components/RequestDetail.tsx`：展示 captureOrigin/sseRetention。
  - `web/src/locales/en-US.ts`：翻译。

## Edge cases and failure behaviour

- `toolAudit=false`：新请求 `audit_state=off`，无工具行 → verdict `gapped`（列出 audit_off 轮次）；旧请求空状态 → `unknown`。
- 旧库升级：老 `requests` 行 `tool_audit_state=""`、老工具行 `source=""`；不迁移/不回填；verdict 永不把它们判 complete。
- count_tokens：`audit_state=skipped`；不计入 turns/evidence/verdict；仍可能出现在 `ConversationDetail.turnsList`（现有行为不变），工具链视图忽略。
- 重试（同 sid）：`Facts` 状态按优先级合并；一次请求只落一行一状态。
- 工具行写入失败：沿用 phase 1 只记日志、不标记已见；`source` 与结果一起失败，下次可重试。
- `limit` 截断：`truncatedCalls=true` + gap `truncated_calls`；未知 conversation → `unknown` + 空数组。
- 会话 >1000 轮：分析只覆盖返回的前 1000 轮 + gap `truncated_turns`。
- 无 capture / capture 已过期（24h 保留短于 168h 请求）：evidence 的 `missing` 增长，但不影响工具审计 verdict（工具行自身 168h 保留）。
- 无结果调用：末轮 pending 不判 gap；中间轮判 `missing_result`；UI 一律显示 `未记录结果`，不推断成功。
- Gemini 重复：按 §2 合并；无法匹配的响应侧行保留为无结果尾调用并带 heuristic caveat。
- 旧 UI 客户端：忽略新增字段；`?request=` 形状不变。

## Testing

- **`internal/stats`**：
  - 迁移：新库建列、旧库 `ensureColumns` 补列后读写默认空；`Insert/Get/Query` 回环 `tool_audit_state`；`PutToolCalls` 插入 source 且冲突保留首见 source。
  - 纯计算：complete / gapped（逐 gap kind）/ unknown（全 legacy、无轮次、全 off）/ skipped 忽略；混合 legacy+ok → gapped；caveat 不降级；`missing_result` 末轮 pending vs 中间 gap；`tail_call_missing` 仅线程末轮；`originTurn` 归属（response vs request 前一非 skipped 轮、`originUnknown`）；线程键分组（agentId / subagent / main）；evidence 各计数（含过期缺失、legacy capture、truncated_fields）。
  - Gemini 去重：响应 `gemini:resp:` + 紧邻下一轮请求 `gemini:` 同 name+args 合并并取结果；非紧邻/不同 args 不合并；多个相同调用 FIFO；无结果候选也合并。
  - `ToolAuditConversation` 查询：turns + captures join、>1000 轮 `truncated_turns`、limit 截断 `truncated_calls`、未知 conversation。
  - recorder：`Record` 写入 `tool_audit_state` 与 `source=response/request`；`toolAudit=false` 写 `off`。
- **`internal/rewriter`**：请求方向上报 `ok`/`off`/`skipped`；响应方向不上报；`Facts.AddToolAuditState` 合并优先级。更新现有 sink stub。
- **`internal/admin`**：`GET /api/stats/tool-calls?conversation=` 响应含 `completeness`/`evidence` 与 `source`/`originTurn`；`?request=` 不含它们；未知 conversation 返回 unknown；鉴权 401/503/400/limit 行为保持；`handleRequest` 详情透出 `auditState`。
- **Web**：
  - client：`getToolCalls` URL 与查询参数。
  - `ToolChain` SSR 测试：三种 verdict 横幅文案、gap 标签与可点击轮次、caveat、evidence 行、无结果占位、截断提示、heuristic 标签、主对话/子代理分组、短/长参数折叠、空状态、`truncatedCalls` 底部提示。
  - `Requests.dom.test.tsx`：会话 focus 下切到 `工具链` 后调用 `getToolCalls` 并渲染工具链；切回 `对话` 恢复轮次列表；点击 gap/轮次打开请求详情（或至少触发选择回调）。
  - `RequestDetail`：展示 `captureOrigin`/`sseRetention`。
  - i18n：新增关键中文键的 en-US 翻译断言。
- **门禁**：
  - Go：`GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`
  - Web：`cd web && npm test && npm run build`

## Decisions taken here

- Phase 2 范围 = 工具链终端视图 + 完整性横幅（不含消息气泡/transcript 视图）。
- 完整性以工具审计证据为准（方案 A）；capture 仅作为 evidence 摘要，不影响 verdict。
- 新增 `requests.tool_audit_state` 与 `request_tool_calls.source` 两个 additive 列；旧行空值一律按 unknown/legacy 处理。
- Verdict 优先级：`unknown`（全 legacy/无审计）> `gapped`（任一 gap）> `complete`；caveat 不降级。
- Gap 类型：`truncated_turns`、`truncated_calls`、`legacy`、`audit_off`、`audit_unavailable`、`arguments_truncated`、`result_truncated`、`orphan_result`、`missing_result`、`tail_call_missing`。
- Gemini 响应侧/请求侧启发式行在读时按“紧邻下一轮 + name+args”合并；旧行 `source=""` 通过 `gemini:resp:` 前缀识别为响应侧。
- API 复用 `GET /api/stats/tool-calls?conversation=` 增量返回 `completeness`/`evidence`；`?request=` 不变。
- UI 不新增页面：会话 focus 内 `Segmented` 切换；工具链按 agent 线程分组（主/子代理/来源未知），终端风格等宽展示，默认折叠长文本。
- 轮次编号与 `ConversationDetail` 一致（skipped 占号但不参与判定/线程）。
- 未经过 rewriter 审计通道的新请求记 `tool_audit_state=unavailable`；旧行保持 `""`。
- 孤立 result-only 行保留输出并标 `orphan`，产生 `orphan_result` gap。
- `tail_call_missing` 仅对 `auditState=="ok"` 的线程末轮生效。
- 不做 hash 校验、不做全量 SSE、不回填历史。

## Approver defaults（待确认）

- 工具链视图默认进入仍为 `对话`（工具链需手动切换）。
- 参数/结果原始文本折叠阈值：超过 6 行或 400 字符默认折叠。
- 前端拉取上限 1000，默认 `limit` 兼容现有 100。
- 请求详情只展示 `captureOrigin`/`sseRetention` 标记，不新增 audit facts 区块。

## Builder check resolutions（2026-12-18，均为设计侧决定）

1. 未经过 rewriter 的新请求由 Recorder 写 `unavailable`；旧行 `""` 仍为 legacy；新增 gap `audit_unavailable`。
2. Gemini 去重同时识别 `source=""` 旧行（按 `gemini:resp:` 前缀），让 phase 1 旧数据也受益。
3. `tail_call_missing` 仅对线程末轮 `auditState=="ok"` 生效；既有调用行的判定接受任何非空 `toolName` 且首见轮为该轮的行（含旧 source）。
4. `turn`/`originTurn` 编号沿用 `ConversationDetail`（含 skipped 占号），两个视图 T 编号一致。
5. 孤立 result-only 行保留在 `calls` 并标 `orphan`，不进 missing/tail/Gemini 去重，产生 `orphan_result` gap。
6. 首见轮不在 1000 轮窗口内的调用：`originUnknown=true`、线程退化为 `agent:<id>` 或 `unknown` 组；不硬归主对话。

