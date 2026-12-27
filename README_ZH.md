<p align="center">
  <img src="docs/assets/logo.png" alt="Cuttle Logo" width="128" />
</p>

# Cuttle

**一个入口，所有方言。**

[English](README.md) | 简体中文

Cuttle（乌贼）是一款轻量、自托管的 LLM 网关，内置实时可视化控制台。正如乌贼拥有多条触手、灵活拟态且隐于无形一样，Cuttle 用一个稳定的统一入口为你连接多家大模型服务商，自动完成协议转换，并以**可视化拓扑图、灵活的动态路由，以及承袭自 [GOST](https://github.com/go-gost/gost) 的全链路可观测性**为核心，让你像看懂一张地铁图一样掌控每一次大模型请求。

![Cuttle 控制台拓扑总览](docs/assets/demo.gif)

*实时拓扑总览：直观呈现入口、路由、节点与服务商之间的实时流量、输出速度与健康状态。*

---

## 核心特色

### 1. 所见即所得的可视化拓扑图
告别在冗长配置文件和枯燥表格里盲猜流量去向。Cuttle 内置了一张「**入口 → 路由 → 节点 → 服务商**」的交互式拓扑画布：
- **实时监控视图**：每一笔经过网关的请求都会以流量光点呈现，直观展示各节点的实时输出速度（tokens/s）、请求量、错误率以及主备回退标记。
- **拖拽即编排**：切换到编辑模式，直接拖拽连线即可绑定入口、路由、节点与服务商，保存后无需重启立即热生效。
- **改名不丢记录**：每个实体都拥有独立且不可变的内部 ID，随时重命名服务商、路由或密钥，历史统计与拓扑排版都会完整保留。

### 2. 灵活强大的动态路由
无论你只是想把多个 API Key 轮着用，还是搭建复杂的多模型分流策略，Cuttle 都能平滑承接：
- **多协议自动互通**：同时接入 OpenAI（Chat Completions / Responses）、Anthropic Messages 和 Gemini 接口，自动在客户端与上游服务商之间转换协议。
- **多策略调度与自动容灾**：支持顺序、轮询、随机、会话粘性等多种调度策略，支持多 Key 均衡、主备节点切换、按状态码自动重试，以及账号级别的 Key 固定绑定。
- **按场景智能分流**：自动识别 AI 编程工具（如 Claude Code、Codex、OpenCode 等）发出的**子代理（Subagent）**与**上下文压缩（Compact）**请求，可将它们独立路由到更经济或隔离的通道，同时不打断主对话的缓存命中。
- **外部命令探针与自动回退**：可为路由绑定自定义检测脚本（例如检测余额、额度窗口或线路状态），一旦探针不通过即自动平滑切到备用路由，并在拓扑图上醒目标注「回退」。
- **省心的客户端兼容细节**：自动处理非 Anthropic 模型下的本地 `count_tokens` 估算、思考强度（Reasoning Effort）自动降档、上下文溢出错误格式转换，让各类 AI 客户端开箱顺滑。

### 3. 承袭自 GOST 的可观测性与可靠性
Cuttle 底层基于成熟的网络隧道与转发框架 **[GOST](https://github.com/go-gost/gost)** 构建，天然继承了其稳健的连接调度、节点健康标记、自动摘除与恢复能力，并针对大模型场景补齐了开箱即用的观测体系：
- **实时流式指标**：通过 WebSocket 实时推送拓扑指标，支持细至 1 分钟的时间窗口切换，内置请求量、耗时分布（P50 / P95）、Token 与缓存命中率统计。
- **工具链**分别展示模型提议和客户端回传的结果。即使会话在流式调用后结束，仍可查看已完整提议的工具调用。详见[协议覆盖与存储上限](docs/reference.md#stats)。
- **端到端排障追踪**：每次请求自动附带唯一关联 ID（`X-Cuttle-Request-ID`），提供精细的错误归因、**流式“假 200”中途截断检测**，以及按需开启的请求/响应预览捕获（自动过滤密钥等敏感请求头）。
- **本地用量 + 上游真实余额曲线**：内置 SQLite 记录每个网关密钥与服务商的长期用量，同时支持后台定时拉取主流服务商（如 DeepSeek、OpenRouter、CommandCode、OpenCode Go 等）的真实余额与额度窗口，直接绘制变化曲线。

---

## 1 分钟快速上手

Cuttle 无需外部数据库（内置 SQLite），也无需提前手写配置文件，启动即用。

### 方式一：Docker 运行（推荐）

```bash
docker run -d --name cuttle \
  -p 8787:8787 \
  -p 8788:8788 \
  -v cuttle-data:/data \
  ghcr.io/ginuerzh/cuttle:latest
```

查看容器日志，获取首次启动自动生成的一次性管理员密码：

```bash
docker logs cuttle
```

如需自己指定初始密码，可在命令中添加 `-e CUTTLE_ADMIN_PASSWORD='你的密码'`（8–72 位）。

### 方式二：下载预编译程序

1. 前往 [GitHub Releases](https://github.com/ginuerzh/cuttle/releases) 下载对应系统（Linux / macOS / Windows）的压缩包并解压。
2. 直接启动：

```bash
./cuttle serve
```

首次运行会自动在默认数据目录生成配置文件和统计数据库，并在终端打印初始管理员密码。

---

## 三步完成首次配置

在浏览器打开 **`http://localhost:8788`**，使用日志中的密码登录控制台：

1. **添加服务商（Providers）**：选择内置预设（DeepSeek、OpenRouter、Gemini、OpenCode、CommandCode 等）或自定义接口，填入上游 API Key（密钥在控制台仅写入不回显）。
2. **在拓扑图上拖拽连线（Overview）**：创建节点（服务商 + 模型）、路由（调度与重试策略）和入口（匹配客户端请求的模型名），切换到编辑模式连线保存即可生效。
3. **创建网关密钥（Gateway Keys，推荐）**：为不同客户端分发独立密钥，既保障安全，也能按密钥分别统计用量。

---

## 接入你的 AI 客户端

把你的客户端（Claude Code、Codex、Cursor、ChatBox、各类 SDK 等）的接口地址指向 Cuttle 的数据面端口 **`http://localhost:8787`** 即可：

| 客户端协议 | Base URL | 认证方式 |
| --- | --- | --- |
| OpenAI 兼容 | `http://localhost:8787/v1` | `Authorization: Bearer <网关Key>` |
| Anthropic / Claude | `http://localhost:8787` | `x-api-key: <网关Key>` |
| Gemini | `http://localhost:8787` | `x-goog-api-key: <网关Key>` |

---

## 常用环境变量与安全建议

所有环境变量均为可选；监听地址与初始密码仅在**首次生成配置**时生效，后续均以控制台和配置文件为准：

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `CUTTLE_DATA` | 系统配置目录（Docker 中为 `/data`） | 配置文件与 SQLite 统计数据库的存放目录 |
| `CUTTLE_LISTEN` | `:8787` | 网关数据面监听地址（供 AI 客户端连接） |
| `CUTTLE_ADMIN_LISTEN` | `127.0.0.1:8788`（Docker 中为 `:8788`） | Web 控制台监听地址 |
| `CUTTLE_ADMIN_PASSWORD` | 随机生成并打印到日志 | 首次启动的管理员密码（配置中仅保存哈希） |

**安全建议**：
- **对外开放前请创建网关密钥**：未配置任何 Gateway Key 时，数据面端口默认允许访问。
- **管理控制台请勿直接裸露公网**：`8788` 端口默认仅提供 HTTP，远程访问请前置带 HTTPS 的反向代理，并开启 `/api/events` 的 WebSocket 转发。

---

## 进阶文档与源码构建

- **完整技术与配置参考**：见 [docs/reference.md](docs/reference.md)
- **Docker 进阶与配置挂载**：见 [DOCKER.md](DOCKER.md)
- **完整 YAML 手动配置示例**：见 [example.yaml](example.yaml)（修改后发送 `SIGHUP` 即可热重载）
- **从源码构建**（需要 Go 1.26.4+ 与 Node.js 22+）：

```bash
(cd web && npm ci && npm run build)
GOWORK=off go build -o cuttle .
```
