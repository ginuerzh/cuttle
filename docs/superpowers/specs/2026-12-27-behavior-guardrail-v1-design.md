# Cuttle 大模型行为层可观测与安全护栏设计方案（V1 · 红队精简版）

## 1. 背景、定位与 V1 边界

当 Claude Code、OpenCode、Codex 等编码 Agent 和后台自治应用通过 Cuttle 网关（`:8787`）调用工具时，模型发出的 `tool_use` 是它对外部世界产生真实副作用和成本失控的核心入口。

经过红队复核，V1 坚守网关的**透明、零篡改、跨平台**原则：不替客户端偷偷改写 Shell 命令，不做终端日志复读机，只聚焦三件 100% 确定性、立刻产生省钱与防事故价值的实事：

1. **流式全量工具审计底座**：补齐 SSE 流式 `tool_use` 录制，消除最后一轮或失败轮的审计盲区。
2. **高信噪比异常与风险诊断**：基于已有 `toolaudit` 事实，零延迟自动抓出 **Prompt Cache 击穿、工具死循环、凭据外泄链、高危不可逆命令**，通过“异常与高危审计收件箱”呈现在控制台。
3. **零篡改的告警与无人值守硬阻断**：面向后台自治 Agent 和共享 `GatewayKey`，提供 `observe` / `alert`（Webhook）/ `block`（fail-closed 拦截）三档策略，并与现有 L2 `safeguards.classifier` 形成双层漏斗。

### V1 明确不做（Non-Goals）
- **不做远程 Shell 原地 `&&` 自动备份包裹**：经红队复核，`git stash create` 会漏掉 untracked 新建文件、`cp -a` 遇大目录易打爆 `/tmp`、POSIX 语法在 Windows 下会直接破坏正常命令、且无法保护数据库/云资源。文件级备份属于本机客户端 Hook 或独立沙箱的职责，远程网关保持零篡改。
- **不做重型“全程聊天/工具日志回放器”**：交互式终端用户无需浏览器复读机，前端只聚焦异常、高危和事后溯源。
- **不做容器化录制回放执行器**：留待未来独立评估，不耦合进网关数据面。
- **不引入新数据库**：继续复用 Cuttle 现有嵌入式 SQLite。

## 2. 整体数据流与现有模块落点

```text
Client (Claude Code / OpenCode / Codex / 后台 Agent / SDK)
   │  HTTP / SSE (:8787)
   ▼
[internal/rewriter]   ◄── 仅 block 模式对 tool_use 块做短缓冲；observe/alert 零缓冲实时透传
   │  1. 拼装完整 tool_use 参数（复用 safeguards content-block 收集器）
   │  2. L1 确定性规则判定 (internal/guardrail，微秒级)
   │  3. observe → 仅打标 | alert → 异步推 Webhook | block → fail-closed 拦截
   │  4. (可选) L1 模糊高危 → 转发现有 L2 internal/safeguards.classifier
   ▼
[internal/toolaudit]  ◄── 统一抽取请求侧 tool_result 与响应侧完整流式 tool_use
   │
   ▼
[internal/stats]      ◄── SQLite 持久化行为风险字段 + 会话级异常诊断（Cache击穿/死循环/外泄链）
   │
   ▼
[web/src/pages]       ◄── 异常与高危审计收件箱（Audit & Anomalies）+ 精简会话行为链
```

| 现有模块 | V1 改动职责 |
| :--- | :--- |
| `internal/toolaudit` | 补齐 `response.go` 对 Anthropic / OpenAI Chat SSE 流式 `tool_use` 的拼装，消除漏录 |
| `internal/guardrail`（新增） | 动作归一化分类、L1 确定性高危规则引擎、跨步异常诊断（外泄链 / 死循环 / Cache 击穿） |
| `internal/stats` | 扩展 `tool_calls` 风险字段与会话异常查询，提供 `/api/audit/anomalies` 与 `/api/conversations/:id/timeline` |
| `internal/rewriter` | PR 3 接入 `alert` 异步通知与 `block` 块级短缓冲阻断（绝不改写用户命令内容） |
| `internal/config` | 新增 `gateway.guardrails`、`routes[].guardrailMode` 及按 `gatewayKey` 的策略覆盖 |
| `web/src/pages` | 新增“异常与高危审计”视图，从异常条目一键下钻到精简后的会话行为链 |

## 3. 模块一：流式补齐与行为风险归一化

### 3.1 补齐流式 `tool_use` 拼装（PR 1 核心）
目前 `internal/toolaudit/response.go` 仅提取非流式响应和 Responses API 终态帧，未拼装 Anthropic（`content_block_start` / `input_json_delta` / `content_block_stop`）与 OpenAI Chat（`delta.tool_calls`）的流式 delta。

V1 抽取 `internal/safeguards/review.go` 中已有的按 `content_block index` 拼装逻辑供 `toolaudit` 复用：
- 无论客户端下一轮是否回传历史、是否崩溃或被中止，响应流结束时完整 `Call`（`CallID`、`ToolName`、`Arguments`）均可靠落库。
- 全程旁路解析，不增加 `observe` 模式的任何首字延迟（TTFT）。

### 3.2 跨客户端动作归一化（Action Taxonomy）
将 Claude Code、OpenCode、Codex、Cursor 及常见 MCP 工具调用统一归类为 6 类：

| 动作类别 (`action_category`) | 典型工具名与命令特征 | 视图默认处理 |
| :--- | :--- | :--- |
| `read` | `Read`、`Glob`、`Grep`、`LS`、`Bash(ls/cat/rg/git status/git diff/go test)` | **默认折叠**为计数气泡 |
| `write` | `Edit`、`Write`、`MultiEdit`、`Bash(sed -i/tee/重定向写入)` | 精简展示目标路径与成败 |
| `destructive` | `Delete`、`Bash(rm/git reset --hard/git clean/git push --force/DROP/TRUNCATE/kubectl delete)` | **红色高亮**，进入异常审计收件箱 |
| `network` | `WebFetch`、`Bash(curl/wget/nc/scp/rsync/ssh)` | 高亮目标主机/域名 |
| `secrets` | 读取或匹配 `.env`、`~/.ssh`、`~/.aws`、`~/.kube`、`credentials`、`id_rsa` | **橙/红高亮**，激活外泄链监控 |
| `unknown` | 未命中的自定义 MCP 工具或复杂脚本 | 展示工具名与参数摘要 |

### 3.3 SQLite 增量字段（向后兼容）
在现有 `tool_calls` 表（由 `internal/stats/store.go` 与 `recorder_toolaudit.go` 维护）增量追加 5 个可空列，旧数据平滑兼容：
- `action_category TEXT`
- `risk_level TEXT`（`none` / `low` / `medium` / `high`）
- `risk_tags TEXT`（JSON 数组，如 `["rm_force", "secret_exfil_chain"]`）
- `target_summary TEXT`（提取的关键操作目标，如 `./data/app.db`、`origin main`）
- `guard_action TEXT`（`none` / `flagged` / `alerted` / `blocked`）

## 4. 模块二：L1 确定性规则与省钱/安全异常诊断

### 4.1 单步 L1 高危规则（微秒级，跨 OS 通用）
规则按命令词法与参数特征匹配，零模型延迟：

| 规则 ID | 匹配特征 | 风险等级 | 说明 |
| :--- | :--- | :--- | :--- |
| `rm_destructive` | `rm` 含 `-r`/`-R`/`-f`，或 Windows `Remove-Item -Recurse -Force` / `rmdir /s` | `high` | 不可逆文件删除 |
| `git_destructive` | `git reset --hard`、`git clean -fd`、`git push --force`/`-f`、`git branch -D` | `high` | 丢失未提交改动或改写远端历史 |
| `db_destructive` | `DROP TABLE`/`DROP DATABASE`/`TRUNCATE`/无 `WHERE` 的 `DELETE FROM` | `high` | 不可逆数据清空 |
| `secret_access` | 路径或参数涉及 `.env`、`~/.ssh`、`~/.aws`、`~/.kube`、`id_rsa`、`credentials.json` | `medium` | 敏感凭据读取，联动外泄链检查 |
| `pipe_to_shell` | `curl ... \| sh` / `wget ... \| bash` / `iwr ... \| iex` | `high` | 远程脚本直接执行 |
| `infra_delete` | `kubectl delete`、`terraform destroy`、`docker system prune -a` | `high` | 基础设施销毁 |

### 4.2 三类高价值会话级异常诊断（直接省钱 + 防事故）
完全基于 Cuttle 已采集的 `toolaudit` 事实计算，不烧任何 LLM Token：

1. **Prompt Cache 击穿归因（`cache_bust` — 直接省钱）**
   - 同 `conversation_id` 相邻两轮请求中，`cached_tokens` 较上一轮骤降超过 50%（且上一轮 `cached_tokens >= 4096`），同时 `system_sha256` 发生变化或工具定义集合变动。
   - 直接标出触发击穿的那一轮 `request_id`，帮助开发者秒查“为什么突然开始全额计费”。
2. **工具死循环检测（`tool_loop` — 止损烧 Token）**
   - 同会话内，同一 `tool_name` 连续 `is_error = true` ≥ 3 次，或在最近 6 轮内对相同 `target_summary` 重复调用 ≥ 4 次。
3. **凭据外泄链（`secret_exfil_chain` — 高危安全防线）**
   - 同会话最近 3 轮内出现 `secrets` 读取，随后紧跟 `network` 外发操作（`curl`、`wget`、`scp`、外网 Webhook），立即将整条链升级为 `high` 风险并触发告警。

### 4.3 与现有 L2 `safeguards.classifier` 的双层协作
- L1 判定为 `read` → 微秒级直接放行，跳过 L2 分类器（消除 30s 等待与无效 Token 账单）。
- L1 判定为明确 `high` → 直接执行配置的 `observe` / `alert` / `block`。
- L1 判定为 `unknown` 或模糊高危 → 仅在开启 L2 `classifier` 时转发给外部审查模型。

## 5. 模块三：异常与高危审计收件箱（克制的前端视图）

不做“终端日志复读机”，前端只新增两个轻量聚焦入口：

1. **异常与高危审计收件箱（`GET /api/audit/anomalies`）**
   - 默认只展示最近 24 小时 / 7 天内触发了 **`high` 高危动作、`secret_exfil_chain`、`tool_loop`、`cache_bust`、`blocked`** 的会话列表。
   - 支持按 `GatewayKey`、异常类型和风险等级筛选，让用户 5 秒内看清“哪些后台 Agent 出了异常或异常烧钱”。
2. **精简会话行为链（`GET /api/conversations/{id}/timeline`）**
   - 从审计收件箱或现有 `Requests.tsx` 点击 `ConversationID` 进入。
   - 顶部仅放一条紧凑汇总：`变更 X 次 · 高危 Y 次 · 报错 Z 次 · 异常标签`。
   - 连续 `read` 节点默认折叠为单行摘要，只高亮展开变更、报错、缓存击穿点与高危节点。

## 6. 模块四：零篡改告警与无人值守硬阻断（PR 3）

面向后台定时 Agent、CI 任务和团队共享 `GatewayKey`，提供绝对透明、跨平台一致的网关护栏：

- **`observe`（默认）**：零缓冲实时流式透传，仅旁路打标入库。
- **`alert`**：零缓冲实时透传，命中 `high` 风险或跨步异常时，异步向配置的 Webhook（飞书 / Slack / 钉钉 / 自定义 HTTP）推送精简告警卡片（含 `GatewayKey`、规则 ID、`target_summary` 与控制台直达链接）。
- **`block`**：仅对响应中的 `tool_use` / `tool_calls` 块做短缓冲（纯文本照常实时透传）；命中 `block` 规则时 **fail-closed 阻断该次工具调用**，不改写原命令，直接向客户端返回明确的网关拦截原因，迫使模型停止或换方案。

### 配置示例（`config.yaml`）
```yaml
gateway:
  guardrails:
    mode: observe              # off | observe | alert | block
    webhookUrl: ""             # alert/block 时异步推送的告警地址
    webhookTimeout: 5s
    disableRules: []
    customRules:
      - id: protect_prod_db
        match: "(?i)prod[-_]?db|production\\.env"
        action: block

gatewayKeys:
  - id: nightly-agent
    guardrailMode: block       # 无人值守 Key 单独开启硬阻断，交互式个人 Key 保持 observe
```

> **底层前置依赖**：PR 3 启用 `block` 流式短缓冲前，需同步升级 `go.mod` 中的 `go-gost/x` 版本，以包含定长缓冲 SSE 截断修复（`go-gost/x#180`）。

## 7. 分期交付计划与 PR 1 代码落点

严格控制在 **3 个独立小 PR**，每个 PR 都能单独上线产生价值：

| 阶段 | 交付内容 | 核心验收标准 |
| :--- | :--- | :--- |
| **PR 1（立即可做）：流式审计补齐 + L1 规则与异常诊断** | 补齐 `toolaudit` SSE 流式拼装；新增 `internal/guardrail`；扩展 SQLite 字段与 3 类异常诊断 | 覆盖四协议流式单测；最后一轮工具调用零漏录；L1 单次判定 < 0.2ms；在真实录制样本上准确检出 `cache_bust` 与 `tool_loop` |
| **PR 2：异常与高危审计收件箱 UI** | `/api/audit/anomalies` + `/api/conversations/:id/timeline`；前端收件箱与精简折叠行为链 | 自己跑 5 个真实会话，5 秒内能在收件箱定位缓存击穿、死循环和高危命令 |
| **PR 3：Webhook 告警 + 无人值守 Key 硬阻断** | 升级 `go-gost/x`；接入 `alert` 异步 Webhook 与 `block` 块级短缓冲拦截；补一次真实 Claude Code 会话验证 | 纯文本 TTFT 无明显波动；无人值守 Key 触发 `rm -rf` / `DROP TABLE` 时 100% 拦截且推送告警，绝不改写正常命令 |

### PR 1 具体代码改动清单（直接对齐当前仓库）
1. `internal/toolaudit/response.go` & `response_test.go`：新增流式 SSE `tool_use` 块拼装器（支持 Anthropic `content_block_*` 与 OpenAI Chat `delta.tool_calls`），补齐四协议流式单测。
2. `internal/guardrail/`（新包）：
   - `classify.go`：跨客户端工具名映射与 6 类 `ActionCategory` 归一化、`target_summary` 提取。
   - `rules.go`：6 条内置 L1 高危规则与自定义正则扩展接口。
   - `anomalies.go`：`cache_bust`、`tool_loop`、`secret_exfil_chain` 三类会话级异常判定纯函数。
3. `internal/stats/store.go` & `recorder_toolaudit.go` & `toolcalls.go`：SQLite 幂等 `ALTER TABLE` 增量迁移 5 个风险列，录制时自动调用 `guardrail` 写入分类、风险等级和异常标记。
