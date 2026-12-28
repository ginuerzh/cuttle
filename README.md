<p align="center">
  <img src="docs/assets/logo.png" alt="Cuttle Logo" width="128" />
</p>

# Cuttle

**One endpoint, every dialect.**

English | [简体中文](README_ZH.md)

Cuttle is a lightweight, self-hosted LLM gateway with an embedded real-time admin console. Named after the **cuttlefish**—many arms, rapid mimicry, and near-invisible camouflage—Cuttle connects multiple LLM providers behind one stable endpoint, converts between API dialects automatically, and puts **an interactive visual topology, flexible dynamic routing, and full-stack observability inherited from [GOST](https://github.com/go-gost/gost)** right in your browser.

![Cuttle admin console overview](docs/assets/demo.gif)

*Live topology overview: entrypoints, routes, nodes, and providers with real-time traffic flow, output speed, and health indicators.*

---

## Core Highlights

### 1. Interactive Visual Topology
Stop guessing where your traffic goes by reading hundreds of lines of YAML. Cuttle gives you a live **Entrypoint → Route → Node → Provider** canvas in your browser:
- **Live Monitor Mode**: Watch requests flow across connections in real time, with per-node output speed (`tokens/s`), request and error counters, and clear fallback badges.
- **Drag-and-Drop Editing**: Switch to Edit mode and drag cards together to connect entrypoints, routes, nodes, and providers. Changes hot-reload immediately with zero restarts.
- **Rename Without Losing History**: Every entity carries an immutable internal ID, so renaming providers, routes, or keys preserves all historical metrics and topology layouts.

### 2. Flexible Dynamic Routing
Whether you just want to rotate a few API keys or orchestrate multi-model routing across teams and tools, Cuttle adapts cleanly:
- **Automatic Protocol Translation**: Accepts OpenAI (Chat Completions & Responses), Anthropic Messages, and Gemini requests, translating seamlessly to each provider's native API.
- **Smart Scheduling & Failover**: Supports `fifo`, `round`, `random`, and `sticky` session routing, multi-key balancing, backup nodes, status-code retry budgets, and account-level key pinning.
- **Workload-Aware Traffic Splitting**: Automatically detects **subagent** and **context compaction** requests from AI coding tools (such as Claude Code, Codex, and OpenCode), letting you route them to cheaper or isolated routes without disrupting your main conversation's prompt cache.
- **Command Probes & Auto-Fallback**: Attach custom probe commands to route bindings (for example, checking upstream quota windows, balances, or proxy health). When a probe fails, traffic automatically falls back to a backup route and surfaces clearly on the topology map.
- **Built-In Client Compatibility**: Handles local `count_tokens` estimation and `/api/hello` connection warming for non-Anthropic upstreams, automatically clamps unsupported reasoning effort levels, and reshapes context-overflow errors into the client's native format.

### 3. Observability & Reliability Inherited from GOST
Built on top of the battle-tested **[GOST](https://github.com/go-gost/gost)** networking and forwarding engine, Cuttle inherits resilient connection handling, node health marking, and automatic failure eviction—extended with purpose-built LLM observability:
- **Real-Time Streaming Metrics**: Live WebSocket updates with lookback windows down to 1 minute, tracking throughput, P50/P95 latency percentiles, token volume, and cache hit rates.
- **Tool chain** shows model proposals and results separately, even when the session ends after a streamed tool call. Use the [session overview, thread tracks and call details](docs/reference.md#navigating-long-conversations) to search long conversations and follow repeated subagent dispatches. See [audit coverage and storage limits](docs/reference.md#stats).
- **End-to-End Troubleshooting**: Every request gets a correlation ID (`X-Cuttle-Request-ID`), structured error classification, **streaming truncation detection** (catching silent mid-stream drops behind HTTP 200), and header/body capture whose ladder (`header`/`errors`/`sample`) stores a per-request header snapshot from `header` upward — every header by default, credentials included, unless `stats.capture.headerNames` narrows the set.
- **Local Usage + Live Upstream Balance Curves**: Embedded SQLite stores per-key and per-provider usage history, while a background sampler fetches and plots real upstream balances and quota windows (including DeepSeek, OpenRouter, CommandCode, and OpenCode Go).

---

## Quick Start (1 Minute)

Cuttle needs no external database (SQLite is embedded) and no config file to get started.

### Option 1: Docker (Recommended)

```bash
docker run -d --name cuttle \
  -p 8787:8787 \
  -p 8788:8788 \
  -v cuttle-data:/data \
  ghcr.io/ginuerzh/cuttle:latest
```

Check the container logs for the auto-generated one-time admin password:

```bash
docker logs cuttle
```

To choose your own initial password instead, pass `-e CUTTLE_ADMIN_PASSWORD='your-password'` (8–72 characters).

### Option 2: Prebuilt Binary

1. Download the archive for your platform (Linux, macOS, or Windows) from [GitHub Releases](https://github.com/ginuerzh/cuttle/releases) and extract it.
2. Start Cuttle:

```bash
./cuttle serve
```

On first run, Cuttle creates the config file and SQLite database in your default data directory and prints the initial admin password to stderr.

---

## 3-Step First-Run Setup

Open **`http://localhost:8788`** in your browser and log in with the password from the logs:

1. **Add Providers**: Pick a built-in preset (DeepSeek, OpenRouter, Gemini, OpenCode, CommandCode) or configure a custom endpoint, then enter your API keys (provider keys are write-only and masked in the UI).
2. **Wire Up the Topology (Overview)**: Create your nodes (provider + model), routes (balancing & retries), and entrypoints (model globs), then switch to Edit mode to connect them by drag-and-drop.
3. **Create Gateway Keys (Recommended)**: Issue named access keys for your clients to secure the data plane and track per-client usage.

---

## Connect Your AI Clients

Point your AI tools (Claude Code, Codex, OpenCode, Cursor, ChatBox, or any SDK) to Cuttle's data-plane port **`http://localhost:8787`**:

| Client Protocol | Base URL | Auth Header |
| --- | --- | --- |
| OpenAI-compatible | `http://localhost:8787/v1` | `Authorization: Bearer <gateway-key>` |
| Anthropic / Claude | `http://localhost:8787` | `x-api-key: <gateway-key>` |
| Gemini | `http://localhost:8787` | `x-goog-api-key: <gateway-key>` |

---

## Claude Code auto mode

For native Anthropic routes the default now preserves the safeguards request and beta header. Existing explicit `strip` settings still remove both. Check saved YAML before upgrading. For the supported Claude path, use an eligible Claude model and verify `Auto mode server` in `/status` before and after a tool call. See [review modes and classifier data handling](docs/reference.md#claude-code-tool-review).

## Environment Variables & Security Tips

All environment variables are optional. Listen addresses and the initial password apply only on **first-run config generation**; once created, the config file and console are authoritative.

| Variable | Default | Description |
| --- | --- | --- |
| `CUTTLE_DATA` | User config dir (`/data` in Docker) | Directory for `cuttle.yaml` and `stats.sqlite` |
| `CUTTLE_LISTEN` | `:8787` | Gateway data-plane listen address |
| `CUTTLE_ADMIN_LISTEN` | `127.0.0.1:8788` (`:8788` in Docker) | Admin console listen address |
| `CUTTLE_ADMIN_PASSWORD` | Auto-generated & logged once | First-run admin password (stored as bcrypt hash) |

**Security tips**:
- **Enable gateway keys before exposing port `8787`**: When no gateway keys are configured, the data plane is open by default.
- **Place the admin console behind TLS**: Port `8788` serves plain HTTP; put an HTTPS reverse proxy with WebSocket support (`/api/events`) in front of it for remote access.

---

## Advanced Docs & Building from Source

- **Full Technical & Configuration Reference**: [docs/reference.md](docs/reference.md)
- **Docker Deployment Guide**: [DOCKER.md](DOCKER.md)
- **Complete Manual Config Example**: [example.yaml](example.yaml) (supports hot reload via `SIGHUP`)
- **Build from Source** (requires Go 1.26.4+ and Node.js 22+):

```bash
(cd web && npm ci && npm run build)
GOWORK=off go build -o cuttle .
```
