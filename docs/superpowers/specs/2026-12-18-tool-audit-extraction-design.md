# Tool Audit Extraction（工具链结构化提取 + 五项顺带数据）— Design

Date: 2026-12-18
Repository: `ginuerzh/cuttle`
Status: approved
Target Path: `docs/superpowers/specs/2026-12-18-tool-audit-extraction-design.md`

## Intent

在不改动 `go-gost/x`、`core` 与 `llm-api-converter` 任何仓库的前提下，让 cuttle 在正常转发路径上顺带把每轮请求/响应中的**工具调用链**与五项低成本结构化数据落库，为二期视图（会话窗口「工具链」终端视图、完整性结论横幅）提供可查询、可审计的证据面。

动因（2026-12-18 讨论结论）：

- 数据分析类问题（成本、缓存、延迟、错误、compaction）已被现有标量聚合覆盖，全量 SSE 对此无增量价值。
- 真正缺失的是**取证/审计**能力：某会话里模型执行了哪些工具、参数是什么、结果如何，且结论需可判完整性（区分整轮未捕获、事件只存首尾、流被截断）。
- 全量 SSE 留存方案被否决：存储重（整流 ×2）、需四协议 SSE delta 状态机、压缩 SSE 存在 x 侧盲区。等价证据可由**请求侧拼装好的历史**低价获得——任何真正被执行的工具调用几乎必然出现在下一轮请求的历史中（服务端内置工具如 code interpreter/web search、或客户端不回传结果的场景是已接受缺口）。
- 本设计是分期的一期：**只做提取与落库 + 最小只读查询面，不做新视图**。视图留二期。

## Goals

- **工具链结构化落库（C 混合提取）**：
  - **主通道（请求侧）**：解析四种协议（Anthropic Messages / OpenAI Chat / OpenAI Responses / Gemini）请求体里已组装的工具调用 `{call_id, name, arguments}` 与工具结果 `{call_id, result, is_error}`，按 `call_id` 配对。
  - **兜底通道（响应侧）**：非流式响应体（四协议）与 Responses `response.completed`（及同族 `response.incomplete`/`response.failed`）SSE 事件里已组装的 `function_call`/`custom_tool_call` 项，补录“调用后无下一轮请求”的尾调用（无结果）。Anthropic/Chat 流式尾调用**不做** delta 组装（已接受缺口）。
  - 落到新表 `request_tool_calls`，与 `requests` 同保留期（`retainRequests`，默认 168h），**不**跟随 `capture.retain`（24h）。
- **五项顺带提取**：
  1. **生成参数**：`max_tokens`/`max_completion_tokens`/`max_output_tokens`（按入站协议）、temperature、top_p、stop 字段存在性、`tool_choice`（`type:name` 归一化字符串）→ `requests.gen_params` JSON。
  2. **usage 明细**：`cache_write_tokens`（Anthropic `cache_creation_input_tokens` / Responses `input_tokens_details.cache_write_tokens`）、`reasoning_tokens`（Chat `completion_tokens_details.reasoning_tokens` / Responses `output_tokens_details.reasoning_tokens` / Gemini `thoughtsTokenCount`）→ 两列 `INTEGER`。在 cuttle 侧解析原始响应体/SSE 帧，不改 converter。
  3. **内容构成计数**：每轮请求中 text / thinking / image / document 块数与各自估算 token → `requests.content_counts` JSON。
  4. **工具结果错误标志**：仅协议显式字段（Anthropic `tool_result.is_error`；Gemini `functionResponse.response.error` 存在）→ 工具行 `is_error`。不做文本启发式。
  5. **system prompt 指纹**：system/instructions 文本规范化后的 SHA-256 + token 估算 → `requests.system_sha256` / `system_tokens`。只存哈希与长度，不存原文。
- **完整性标记（为二期判定预留，落库即冻结）**：
  - `request_captures.capture_origin`：`""`（旧行/未知）| `header` | `errors` | `sample` | `rule`。
  - `request_captures.sse_retention`：`""`（旧行/未知）| `first_last`。本期 SSE 捕获路径首事件出现时写 `first_last`；非 SSE 捕获留空。
  - 旧行两列为空 → 二期判 `unknown`，不默认完整。
- **开关与隐私**：`stats.toolAudit`（`*bool`，仿 `conversationTitle`），默认开；关闭时整条提取通道停。参数/结果**原文直存**（批准时确认），只做长度截断，不做写入脱敏。
- **最小 Admin 只读面**：`GET /api/requests/{id}` 详情透出六项新字段；新增 `GET /api/stats/tool-calls?conversation=<id>`（或 `request=<id>`）。

## Non-goals

- 不做新视图（chat 窗口、工具链终端视图、完整性横幅全部留二期）；**不做 web 前端改动**（本期只落 API 与类型字段）。
- 不实现全量 SSE 留存（`sse_retention=full` 的写入路径留待未来合规需求另立项）。
- 不改 `llm-api-converter`、`x`、`core` 任何代码。
- 不回填历史行；不做跨 168h 的长期审计归档；不改进 `rollups` 表结构。
- 不新增 admin 写接口。

## Anti-goals

- **绝不**在请求转发热路径上增加可失败的 IO：提取失败只记 debug 日志，转发结果不变。
- **绝不**改变 `toolAudit=false` 时的任何现有行为（title、tokens、finish 等照常）。
- **绝不**让参数/结果无界落库：单字段硬顶 8 KiB（UTF-8 安全截断）+ 截断标记列；工具名顶 128 字节；请求级上限 256 行（保留文档序前 256，丢弃行不标记已见）。
- **绝不**在 `Insert` 事务内写工具行（工具行失败不得回滚请求行）：`Insert` 提交后独立写入，失败只记日志。
- **绝不**修改 `request_captures` 既有列语义，只新增两列。
- **绝不**重解析 O(N²)：调用与结果按会话级已见集合（scope 维度）过滤，集合只在写入成功后标记。

## Constraints from the repository

- **依赖方向**：新增纯解析包 `internal/toolaudit`（无 cuttle 内部依赖，仅标准库 + `internal/tokenest`）；`internal/rewriter` 调它并通过 `Sink` 上报；`internal/stats.Facts` 实现 `Sink`，`Recorder` 落库。避免 `stats → rewriter` 依赖。
- **落库路径与事务**：`Store.Insert`（`store.go:986`）自管事务并已提交；工具行在 `Recorder.Record` 中 `Insert` 成功后单独调用 `Store.PutToolCalls`，失败只记 `r.log.Errorf`（仿 `PutCapture`，`recorder.go:262-266`）。
- **短路集合作用域**：仿 `Facts.titled`（会话级、容量有界、溢出清表），但标记发生在 `Recorder` 成功写入之后；scope = `conversation_id`，无会话时为 `"req:" + requestID`（此时跨轮去重不生效，靠 upsert 幂等）。rewriter 侧从 `xctx.ClientIDFromContext` 经 `agent.ConversationIDFromClientID` 取同一哈希（与 `Recorder` 的 `agent.SessionIdentity` 一致，已核对 `gateway/session.go`）。
- **rewriter 挂载点**：请求侧在引擎调用前（与 title 提取同侧，`rewriter.go:104` 附近）；响应侧在 `rewriter.go:123-145` 的 `if response && Sink != nil` 块内。`meta.SSEPhase` 真实取值为 `""`/`"start"`/`"event"`/`"end"`；`end` 帧 `b` 为空。响应侧门控：`SSEPhase == ""`（整响应体）或事件帧里嗅到 Responses 终结事件。
- **协议字段词汇**：`inboundProtocol(uri)` 返回 `openai-chat`/`openai-responses`/`anthropic`/`gemini`；`toolaudit` 使用自己的入站协议映射（`/v1/messages`→anthropic、`/v1/messages/count_tokens`→anthropic、`/v1/chat/completions`→chat、`/v1/responses`→responses、`/v1beta/models/`→gemini），不复用目标协议词汇的 `max_tokens.go` 分支。
- **配置注入链**：`cfg.Stats.ConversationTitleValue()` 在 `gateway/build.go:453,469` 传入 `buildVariantHop` → `registerRewriter` → `gwrewriter.Options`；`toolAudit` 完全镜像该链路（新增一个 bool 参数）。
- **列表 vs 详情**：`stats.Request` 新字段用 `json:"-"`，在 `admin.requestView` 用指针影子字段 + `withAudit()`（仿 `withSubagent`，`internal/admin/labels.go:109-122`）仅详情暴露，避免污染列表行。
- **tokenest**：现有仅导出 `EstimateAnthropic`，逐块助手未导出。本设计导出 `EstimateText(text string) float64`、`ImageTokens`、`DocumentTokens`（内部包，非公开 API），四协议块遍历写在新包 `toolaudit` 中。
- **配置校验**：`stats.capture.mode` 已限定 `off|header|errors|sample`；无需新校验。`example.yaml` 必须始终可加载（加 `toolAudit` 是可选 `*bool`）。

## Design

### 1. 纯解析包（新 `internal/toolaudit`）

类型（JSON 字段名即落库/API 形状）：

```go
// toolaudit.go
type Call struct {
    CallID       string `json:"callId"`
    ToolName     string `json:"toolName"`
    Arguments    string `json:"arguments,omitempty"`
    Pairing      string `json:"pairing,omitempty"` // "" | "heuristic"（Gemini）
    FromResponse bool   `json:"-"`
}
type Result struct {
    CallID  string `json:"callId"`
    Result  string `json:"result,omitempty"`
    IsError bool   `json:"isError,omitempty"`
}
type Facts struct {
    Calls         []Call
    Results       []Result
    GenParams     string // JSON of GenerationParams
    ContentCounts string // JSON of ContentCounts
    SystemSHA256  string
    SystemTokens  int
}
type GenerationParams struct {
    MaxTokens   *int     `json:"maxTokens,omitempty"`
    Temperature *float64 `json:"temperature,omitempty"`
    TopP        *float64 `json:"topP,omitempty"`
    HasStop     bool     `json:"hasStop,omitempty"`
    ToolChoice  string   `json:"toolChoice,omitempty"`
}
type ContentCounts struct {
    TextBlocks    int `json:"textBlocks,omitempty"`
    ThinkingBlocks int `json:"thinkingBlocks,omitempty"`
    ImageBlocks   int `json:"imageBlocks,omitempty"`
    DocumentBlocks int `json:"documentBlocks,omitempty"`
    TextTokens    int `json:"textTokens,omitempty"`
    ThinkingTokens int `json:"thinkingTokens,omitempty"`
    ImageTokens   int `json:"imageTokens,omitempty"`
    DocumentTokens int `json:"documentTokens,omitempty"`
}
type UsageDetails struct {
    CacheWrite int
    Reasoning  int
}
```

纯函数（全部无副作用、失败静默返回零值，仿 `extractConversationTitle`）：

- `func ExtractRequest(uri string, body []byte) Facts`
  - 按 §Constraints 的入站协议映射分支；count_tokens 或空体返回零值。
  - **调用/结果解析**：
    - Anthropic：`messages[].content[]`：`type=tool_use` → Call（`id`,`name`,`input` 以 JSON 串存）；`type=tool_result` → Result（`tool_use_id`、`content` 字符串或块数组 text 拼接、`is_error`）。
    - Chat：`messages[]`：assistant `tool_calls[]` → Call（`id`,`function.name`,`function.arguments`）；`role=tool` → Result（`tool_call_id`,`content`,`is_error=false`）。兼容 legacy `function_call`（无 id：合成 `chat:fn:<ordinal>`）。
    - Responses：`input[]`：`type=function_call`/`custom_tool_call` → Call（`call_id` 优先，缺则 `id`；`name`；`arguments` 或 `custom_tool_call.input`）；`type=function_call_output` → Result（`call_id`，`output` 字符串或块数组 text 拼接）。
    - Gemini：`contents[].parts[]`：`functionCall{name,args}` → Call，`call_id` 合成 `"gemini:" + sha256(name+"\x00"+argsJSON)[:16] + ":" + n`（n 为同 name+args 在本请求体中的第 n 次出现，从 1 起），`Pairing="heuristic"`；`functionResponse{name,response}` → Result，按“同轮历史中同名未配对调用 FIFO”配对到 Call 的合成 id，`IsError = response 是对象且含非空 error 键`；配不上则 `call_id = "gemini:orphan:"+name+":"+n`。
  - **生成参数**：按协议读字段（Anthropic/Responses/Chat/Gemini 各自字段表见 Goals）；`tool_choice`：字符串直用；对象取 `type`，若有 name（Anthropic `name`、Chat `function.name`、Responses `name`）则 `"type:name"`；Gemini `toolConfig.functionCallingConfig.mode` 直用。temperature/top_p 用指针记录存在值（0 合法）；stop 存在性：字段存在且非空（`stop`/`stop_sequences`/`stopSequences`）。
  - **内容计数**：在当前请求体上遍历（非增量）：text 块（Anthropic `text`；Chat 字符串/`text`/`input_text`；Responses `input_text`/`text` 与 `input` 字符串；Gemini `text`）、thinking 块（Anthropic `thinking`；Chat `reasoning_content`；Responses `reasoning` item；Gemini `thought` part）、image（Anthropic `image`；Chat `image_url`；Responses `input_image`；Gemini `inlineData`/`fileData` mime 以 `image/` 开头）、document（Anthropic `document`；Responses `input_file`；Gemini 非 image 的 `inlineData`/`fileData`）。估算：文本类 `tokenest.EstimateText`，image 计 `tokenest.ImageTokens`(1600)，document 计 `tokenest.DocumentTokens`(2000)。
  - **system 指纹**：收集 Anthropic `system`（字符串或块 `text`）、Chat/Responses 中 `role` 为 `system`/`developer` 的文本及 Responses `instructions`、Gemini `systemInstruction.parts[].text`（或 `system_instruction`）；各段用 `"\n"` 连接后折叠空白，空 → `""`/`0`；否则 `sha256` hex + `int(math.Ceil(tokenest.EstimateText(norm) * tokenest.DefaultSafetyFactor))`。
- `func ExtractResponseCalls(b []byte, ssePhase string) []Call`
  - `ssePhase == "end"` → nil；`ssePhase == ""` → 解析整响应体；否则把 `b` 当 SSE 帧取 `data:` payload（本地小助手，忽略 `event:`/`id:`/注释行，多 `data:` 行以 `\n` 连接），仅处理顶层 `type` 为 `response.completed`/`response.incomplete`/`response.failed` 且含 `response.output[]` 的事件；其余返回 nil（Anthropic/Chat 流式不组装）。
  - 形状嗅探（非流式按结构，不依赖入站 URI）：Anthropic `content[]` `tool_use`；Chat `choices[].message.tool_calls[]`（`id`/`function.name`/`function.arguments`）；Gemini `candidates[].content.parts[]` `functionCall`（合成 `call_id = "gemini:resp:"+name+":"+n`，`Pairing="heuristic"`）；Responses `output[]`（裸对象或 `response.output[]`）`function_call`/`custom_tool_call`（`call_id` 优先，缺则 `id`；`custom_tool_call.input` 作 arguments）。
  - 所有响应侧 Call 置 `FromResponse=true`，无 Result。
- `func ExtractUsage(b []byte) UsageDetails`
  - 裸 JSON 或 SSE 帧皆可：逐 `data:` 行解析，取各字段最大值。已知路径（覆盖顶层与 `message`/`response` 嵌套包装）：
    - cache_write：`usage.cache_creation_input_tokens`、`message.usage.cache_creation_input_tokens`、`response.usage.input_tokens_details.cache_write_tokens`、`usage.input_tokens_details.cache_write_tokens`
    - reasoning：`usage.completion_tokens_details.reasoning_tokens`、`usage.output_tokens_details.reasoning_tokens`、`response.usage.output_tokens_details.reasoning_tokens`、`usageMetadata.thoughtsTokenCount`
  - 无命中返回零值（调用方仅在有值/有变化时上报）。
- `func TruncateBytes(s string, max int) (string, bool)`：UTF-8 安全截断到 ≤max 字节（回退到合法 rune 边界），`max<=0` 不截；复用常量 `MaxArgumentsBytes = 8 << 10`、`MaxToolNameBytes = 128`、`MaxCallsPerRequest = 256`。

### 2. tokenest 导出（`internal/tokenest/estimate.go`）

```go
// EstimateText returns the calibrated token estimate for plain text.
func EstimateText(text string) float64 { return estimateText(text) }

const ImageTokens = imageTokens
const DocumentTokens = documentTokens
```
不改既有 API/行为。

### 3. Sink 与 Facts（`internal/rewriter/rewriter.go`、`internal/stats/facts.go`）

`Sink` 新增四方法（`Facts` 实现）：

```go
AddToolAudit(sid string, f toolaudit.Facts)
AddUsageDetails(sid string, cacheWrite, reasoning int)
HasToolAuditCall(scope, callID string) bool
HasToolAuditResult(scope, callID string) bool
MarkToolAuditCall(scope, callID string)
MarkToolAuditResult(scope, callID string)
```
（六个方法；`Mark*` 由 `Recorder` 成功写入后调用。）

`Fact` 新增字段：`ToolCalls []toolaudit.Call`、`ToolResults []toolaudit.Result`、`GenParams`、`ContentCounts`、`SystemSHA256`、`SystemTokens`、`CacheWriteTokens`、`ReasoningTokens`。`Facts` 新增两个会话级有界集合 `toolSeen` / `toolResultSeen`（key = `scope+"\x00"+callID`，容量 65536，溢出 `clear`）。`AddToolAudit` 合并：同 CallID 去重（补空字段）；Result 同 CallID 去重；GenParams/ContentCounts/指纹非空写入（后到非空覆盖空）；`AddUsageDetails` 取 max。

### 4. rewriter 挂载（`internal/rewriter/rewriter.go`）

- `Options.ToolAudit bool`（零值 false，由配置注入）。
- 请求方向（引擎前，`isRequest && !isCountTokensURI && opts.ToolAudit && Sink != nil`）：
  ```
  scope := convID; if scope == "" { scope = "req:" + meta.SID }
  f := toolaudit.ExtractRequest(meta.URI, original)
  keep Calls where !Sink.HasToolAuditCall(scope, c.CallID)
  keep Results where !Sink.HasToolAuditResult(scope, r.CallID)
  if any field non-empty { Sink.AddToolAudit(meta.SID, filtered) }
  ```
- 响应方向（`response && Sink != nil` 块内，`opts.ToolAudit && !isCountTokensURI`）：
  - `u := toolaudit.ExtractUsage(b)`；`if u.CacheWrite > 0 || u.Reasoning > 0 { Sink.AddUsageDetails(...) }`
  - `if meta.SSEPhase == "" || meta.SSEPhase == "start" || meta.SSEPhase == "event" { calls := toolaudit.ExtractResponseCalls(b, meta.SSEPhase); if len(calls) > 0 { Sink.AddToolAudit(sid, toolaudit.Facts{Calls: calls}) } }`（函数内部对非终结 SSE 帧返回 nil）。
- 失败降级：所有解析纯函数吞错；不改变 `Rewrite` 返回值/错误。

### 5. 存储（`internal/stats/store.go`）

**新表**（`migrate` 内 `CREATE TABLE IF NOT EXISTS`）：

```sql
CREATE TABLE IF NOT EXISTS request_tool_calls (
    scope              TEXT NOT NULL,
    call_id            TEXT NOT NULL,
    request_id         TEXT NOT NULL DEFAULT '',
    conversation_id    TEXT NOT NULL DEFAULT '',
    agent_id           TEXT NOT NULL DEFAULT '',
    tool_name          TEXT NOT NULL DEFAULT '',
    arguments          TEXT NOT NULL DEFAULT '',
    arguments_truncated INTEGER NOT NULL DEFAULT 0,
    result             TEXT NOT NULL DEFAULT '',
    result_truncated   INTEGER NOT NULL DEFAULT 0,
    result_request_id  TEXT NOT NULL DEFAULT '',
    is_error           INTEGER NOT NULL DEFAULT 0,
    pairing            TEXT NOT NULL DEFAULT '',
    ts                 INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (scope, call_id)
);
CREATE INDEX IF NOT EXISTS idx_tool_calls_conv ON request_tool_calls(conversation_id, ts);
CREATE INDEX IF NOT EXISTS idx_tool_calls_req ON request_tool_calls(request_id, ts);
CREATE INDEX IF NOT EXISTS idx_tool_calls_name ON request_tool_calls(tool_name, ts);
```

Go 类型：
```go
type ToolCall struct {
    Scope              string    `json:"-"`
    CallID             string    `json:"callId"`
    RequestID          string    `json:"requestId"`
    ConversationID     string    `json:"conversationId,omitempty"`
    AgentID            string    `json:"agentId,omitempty"`
    ToolName           string    `json:"toolName"`
    Arguments          string    `json:"arguments,omitempty"`
    ArgumentsTruncated bool      `json:"argumentsTruncated,omitempty"`
    Result             string    `json:"result,omitempty"`
    ResultTruncated    bool      `json:"resultTruncated,omitempty"`
    ResultRequestID    string    `json:"resultRequestId,omitempty"`
    IsError            bool      `json:"isError,omitempty"`
    Pairing            string    `json:"pairing,omitempty"`
    TS                 time.Time `json:"ts"`
}
```
- `PutToolCalls(ctx, calls []ToolCall) error`：单事务逐条 upsert。冲突时：`tool_name/arguments/arguments_truncated/pairing` 仅当现有为空/0 时补入；`result/result_truncated/result_request_id/is_error` 仅当现有 `result==''` 且新值 `result!=''` 时补入；`ts/request_id/conversation_id/agent_id` 保持首见值。
- `ToolCallsByConversation(ctx, conversationID string, limit int) ([]ToolCall, bool, error)`：`WHERE conversation_id = ? ORDER BY ts ASC, call_id ASC LIMIT limit+1`；超 limit 截断并返回 `truncated=true`。
- `ToolCallsByRequest(ctx, requestID string, limit int) ([]ToolCall, bool, error)`：`WHERE request_id = ? ORDER BY ts ASC, call_id ASC LIMIT limit+1`。
- `Cleanup`：`DELETE FROM request_tool_calls WHERE ts < requestsBefore`。

**`requests` 新增列**（`ensureColumns` 加法；`Insert`、`Get`/`scanRequests` 读写）：

| 列 | 类型 | Request 字段（json:"-"） |
|---|---|---|
| `cache_write_tokens` | INTEGER NOT NULL DEFAULT 0 | `CacheWriteTokens int64` |
| `reasoning_tokens` | INTEGER NOT NULL DEFAULT 0 | `ReasoningTokens int64` |
| `gen_params` | TEXT NOT NULL DEFAULT '' | `GenParams string` |
| `content_counts` | TEXT NOT NULL DEFAULT '' | `ContentCounts string` |
| `system_sha256` | TEXT NOT NULL DEFAULT '' | `SystemSHA256 string` |
| `system_tokens` | INTEGER NOT NULL DEFAULT 0 | `SystemTokens int64` |

**`request_captures` 新增列**：`capture_origin TEXT NOT NULL DEFAULT ''`、`sse_retention TEXT NOT NULL DEFAULT ''`；`PutCapture` INSERT/upsert 与 `GetCapture` SELECT/scan 带上；`capture.Capture` 加 `Origin string json:"captureOrigin,omitempty"`、`SSERetention string json:"sseRetention,omitempty"`。

### 6. capture 标记（`internal/capture/capture.go`）

- `Manager.Start`：规则命中 → `Origin="rule"`；`errors` → `"errors"`；`sample` → `"sample"`；新建 session 时写入。
- `Offer`：SSE 分支首次有事件时 `s.capture.SSERetention = "first_last"`。
- attempt 重置路径（`Offer` 中 `request && attempt != s.attempt`）：保留 `Origin`（`prev.Origin`），重置 `SSERetention=""`（新 attempt 重新计）。
- `Recorder` 合成头部快照（`recorder.go:222-226`）：`Origin = snap.Mode`；errors-mode 成功丢弃正文的替换路径（`recorder.go:233-236`）保留 `Origin` 与 `SSERetention`。

### 7. Recorder 落库（`internal/stats/recorder.go`）

`Record` 中取到 `fact` 后：
- 填 `req` 新列：`CacheWriteTokens`, `ReasoningTokens`（来自 `AddUsageDetails`），`GenParams`, `ContentCounts`, `SystemSHA256`, `SystemTokens`。
- `Insert(req)` 成功后构造工具行：
  - `scope := req.ConversationID; if scope == "" { scope = "req:" + req.ID }`
  - 对 `fact.ToolCalls`：行 {Scope, CallID, RequestID: req.ID, ConversationID, AgentID, ToolName(截断128), Arguments(截断8KiB), Pairing, TS: req.TS}；若 `fact.ToolResults` 有同 CallID → 填 Result/IsError/ResultTruncated/ResultRequestID=req.ID；从 results 中消费掉。
  - 剩余 `fact.ToolResults`（调用行此前已存在）→ 行 {Scope, CallID, RequestID: req.ID, Result..., ResultRequestID: req.ID, TS: req.TS}。
  - 截断到 `toolaudit.MaxCallsPerRequest`（256）行；记录被保留的 callID 集合。
  - `PutToolCalls`；成功则对保留行调用 `MarkToolAuditCall(scope, callID)`（若行有 ToolName/Arguments）与 `MarkToolAuditResult(scope, callID)`（若行有 Result）；失败仅 `r.log.Errorf`，不标记。
- 顺序：`Insert` → `PutToolCalls` → `PutCapture`（失败互不影响）。

### 8. 配置开关（`internal/config/config.go`）

```go
ToolAudit *bool `yaml:"toolAudit,omitempty" json:"toolAudit,omitempty"`

func (s Stats) ToolAuditValue() bool {
    if s.ToolAudit == nil { return true }
    return *s.ToolAudit
}
```
`gateway/build.go`：`buildVariantHop(..., conversationTitle, toolAudit bool, ...)`、`registerRewriter(..., conversationTitle, toolAudit bool, ...)`、`gwrewriter.Options.ToolAudit = toolAudit`；两处 `buildVariantHop` 调用传 `cfg.Stats.ToolAuditValue()`。更新所有测试 `buildVariantHop`/`registerRewriter` 调用点。

### 9. Admin 只读面（`internal/admin`）

- `requestView` 影子字段（指针/omitempty，仅详情填）：
  `CacheWriteTokens *int64 json:"cacheWriteTokens,omitempty"`、`ReasoningTokens *int64`、`GenParams string`、`ContentCounts string`、`SystemSHA256 string`、`SystemTokens *int64`；新增 `func (v *requestView) withAudit()` 在 `handleRequest` 中与 `withSubagent()` 一起调用（列表不调用，键不出现）。
- 新路由 `GET /api/stats/tool-calls`（`requireAuth` 组内）→ `handleToolCalls`：
  - stats 禁用 → 503 `stats disabled`。
  - 参数 `conversation` 与 `request` 二选一，都空 → 400 `conversation or request is required`；`conversation` 优先。
  - `limit` 缺省 100，非数字/≤0 取 100，>1000 夹到 1000。
  - 调用 `ToolCallsByConversation` 或 `ToolCallsByRequest`；未知 id 返回空集合。
  - 响应：`{"calls":[...], "truncatedCalls": bool}`，`calls` 永远数组（非 null）。

## Edge cases and failure behaviour

- 非 JSON/未知形状：解析静默返回零值，转发不变。
- count_tokens：整条跳过。
- 上游重试（attempt>0）：同一 sid；请求侧每次 attempt 提取；`Facts.AddToolAudit` 按 CallID 去重，`Mark*` 只在新行写入成功后发生。
- 同一 call 历史回放：`HasToolAuditCall` 过滤已见调用；`HasToolAuditResult` 过滤已见结果。
- Gemini 配对：同 name+args 合成 id；compaction 重排历史时 id 可能变化（已接受限制，`pairing=heuristic` 标记）。
- 截断：arguments/result 各 ≤8 KiB（UTF-8 安全），toolName ≤128 字节；截断置对应 truncated 列。
- 响应侧盲区：Anthropic/Chat 流式尾调用仅靠下一轮请求历史回收；无下一轮则缺失（已接受）。
- 命中 256 行上限的丢弃行不标记已见（下轮可重试）。

## Testing

- `internal/toolaudit`：四协议请求体（各含调用+结果）解析；Gemini 启发式配对与 orphan；`custom_tool_call.input`；Responses `call_id` vs `id`；响应体四形状与 Responses 终结事件帧（含 SSE 帧解析）；生成参数按协议（含 0 值 temperature、stop 存在性、tool_choice 对象）；内容计数与 token 估算；system 指纹（三形状 + 空）；usage 明细路径（含 `message.usage` 与 `response.usage` 嵌套、Gemini `thoughtsTokenCount`）；`TruncateBytes` UTF-8 安全。
- `internal/rewriter`：请求侧提取调用 Sink；`ToolAudit=false` 全跳过；count_tokens 跳过；已见 call/result 被过滤；响应侧非流式/Responses 终结帧提取；usage 明细上报；解析失败不影响转发；`sinkStub` 实现新方法。
- `internal/stats`：`Facts` 合并/去重/取 max/集合有界清除；`PutToolCalls` upsert 补 result 语义；`ToolCallsByConversation`/`ToolCallsByRequest` 排序/limit/truncated；`Cleanup` 连带删除；`requests` 新列回环（Insert→Get）+ 旧库迁移默认值；`request_captures` 两新列回环；`Recorder` 写工具行（调用+结果合并、256 上限、截断标志）且失败不标记已见。
- `internal/capture`：Start 三路径 Origin；Offer SSE 写 `first_last`；attempt 重置保留 Origin 重置 SSERetention；`Recorder` 快照 Origin=snap.Mode 与 errors 替换保留。
- `internal/admin`：`handleToolCalls` 鉴权、400/503、limit 夹取、`truncatedCalls`、未知 id 空数组；`handleRequest` 透出六字段且列表行不含。
- `internal/config`：`toolAudit` 解析、nil 默认 true、显式 false。
- `internal/gateway`：工具开关从配置传到 rewriter（经既有注册链）、既有测试编译通过。
- 门禁：`GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`（无 web 改动）。

## Decisions taken here

- 解析独立成 `internal/toolaudit`，避免 `stats → rewriter` 依赖，纯函数可单测。
- 工具表 PK `(scope, call_id)`，`scope` = conversation_id 或 `req:<request_id>`；结果跨轮 upsert 回填；`ts` 取首见。
- 响应侧仅非流式 + Responses 终结事件；Anthropic/Chat 流式尾调用接受缺失。
- 去重集合会话级、写入成功后标记（仿 title）。
- 工具行在 `Insert` 后独立写入（失败不回滚请求行）。
- 标记列空值=未知（旧行），SSE 捕获只在首事件写 `first_last`，非 SSE 留空。
- 参数/结果原文直存 + UTF-8 安全截断 + 截断列。
- 内容计数按整份请求体每轮计算（放弃增量 claim，换取正确性）。
- `is_error` 仅协议显式字段；无文本启发式。
- 不新增 web 渲染；只落 API 与类型字段。

## Approver defaults confirmed (2026-12-18, user said go)

- arguments/result 硬顶 8 KiB；工具名 128 字节；每请求 256 行。
- 工具行保留期跟随 `retainRequests`（168h）。
- `GET /api/stats/tool-calls` conversation 主键、request 备选；响应 `{calls, truncatedCalls}`。
- 原文直存、不做写入脱敏。
