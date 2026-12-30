<p align="center">
  <img src="./docs/assets/logo.png" alt="Browser Bridge Logo" width="160" />
</p>

<h1 align="center">Browser Bridge</h1>

<p align="center">
  <a href="#-功能特性">功能特性</a> •
  <a href="#-快速开始">快速开始</a> •
  <a href="#-安装">安装</a> •
  <a href="#-省-token-设计">省 token</a> •
  <a href="#-通过-cli-使用">CLI</a> •
  <a href="#-通过-mcp-使用">MCP</a> •
  <a href="#-架构">架构</a> •
  <a href="./README.md">English</a>
</p>

<p>
  <strong>让浏览器成为任意 Agent 的工具：</strong>让任何 AI Agent、LLM 或脚本控制你的本地浏览器。
  可以使用内置 CLI、Claude Code skill，或任何能使用 bridge 协议的集成。
  会话、Cookie 和凭证始终保留在本地。
</p>

<p align="center">
  <img src="./docs/assets/promo-demo.gif" alt="Agent 通过 Browser Bridge 驱动 Gmail，对比整页 token 成本与只读所需容器" width="720" />
  <br />
  <em>15 秒，让浏览器成为任意 Agent 的工具</em>
</p>

<p align="center">
  <strong>一句话介绍：</strong>Browser Bridge 让你的本地 Chrome 成为任何 Agent 的可复用工具。
  一个浏览器，任意 LLM、脚本或终端命令——同时把你的数据保留在本地。
</p>

---

## ✨ 功能特性

- 🤖 **Agent 就绪的接口** —— 一个 bridge 协议，可通过 CLI、Claude Code skill 或自定义集成来消费。
- 🔒 **本地会话，本地控制** —— 复用你已登录的浏览器，无需云端浏览器或同步 Cookie。
- 🔗 **MCP server** —— Streamable HTTP MCP server，向 Claude Desktop、Cursor 等 MCP 客户端暴露浏览器控制工具。
- 🎯 **省 token 的读取** —— 观测先行的 snapshot、定向容器读取与硬上限，把页面噪声挡在 Agent 的上下文之外。
- 🧠 **会记住每个站点的样子** —— 控制层按 host 保存一组**读取策略**，内容来自你的 Agent 实际做过的事：一条有范围的、可复用的读取，它服务的用途，以及它成立所需的结构条件。落地时只告诉 Agent *这个* host 有策略、以及怎么把它们拉出来；Agent 自己去拉——所以一条存下来的断言永远不会伪装成观察结果混进上下文。见 [自我学习](#-自我学习)。

---

## 🚀 快速开始

### 1. 安装 bridge 与扩展

```bash
curl -fsSL https://github.com/dkisser/browser-bridge/releases/latest/download/install.sh | bash
```

在 Chrome 中加载 `~/Browser-Bridge/extension/` 作为解压扩展。bridge 服务会自动启动。

想在使用其他应用时收到审批提醒，可以在扩展侧边栏打开 **Approvals → Desktop notifications**，再允许 Chrome 发送通知。桌面通知只显示待审批数量，不展示网站或操作详情。Chrome 116 及以上版本可点击通知查看审批，Chrome 114–115 需手动打开扩展。将扩展固定到工具栏还可以随时查看角标。

### 2. 发送第一条命令

```bash
# 查看已连接的 Chrome 实例
bridge browser:list

# 新建标签页，并在后续命令中使用返回的标签页 id
bridge --browser <browser-id> tab:new https://github.com
bridge --browser <browser-id> --tab <tab-id> wait:navigation
```

命令会经过 CLI → WebSocket 服务端 → 本地代理 → Chrome 扩展 → 浏览器。

### 3. 从任意 Agent 使用

`bridge` CLI 只是 bridge 协议的一种消费者。Browser Bridge 在 [`./skills`](./skills/browser-bridge/SKILL.md) 中内置了开箱即用的 Claude Code skill；任何能打开 WebSocket 的客户端——例如你自己构建的 MCP server、自定义 SDK 或其他 Agent 框架——都可以用同样的方式发送命令。

详细用法见下方的 [通过 CLI 使用](#-通过-cli-使用) 和 [通过 MCP 使用](#-通过-mcp-使用)。

---

## 📦 安装

### 方案 A：一行命令安装（推荐）

```bash
curl -fsSL https://github.com/dkisser/browser-bridge/releases/latest/download/install.sh | bash
```

安装脚本会下载运行时，在 `~/Browser-Bridge/extension/` 创建扩展的软连接，并自动启动 bridge 服务。你只需在 Chrome 中加载该解压扩展即可。

在 macOS 上，安装脚本还会默认开启登录自启动：一个 per-user LaunchAgent 以监督进程方式运行服务，登录后自动启动，崩溃后自动重启。如需关闭，可在安装时传入 `--no-autostart`，或之后运行 `bridge service disable`（再用 `bridge service enable` 打开）。

如需强制重装同一版本，可传入 `--force`；如需安装指定版本，可设置 `BB_VERSION=vX.Y.Z`。

### 方案 B：一行命令安装并附带 Claude Code skill

如果你已经在使用 [Claude Code](https://claude.ai/code)，先克隆仓库，然后在项目根目录运行安装脚本并传入 `--with-skills`，即可同时安装 Browser Bridge 和 `./skills` 目录下的 skill：

```bash
git clone https://github.com/dkisser/browser-bridge.git
cd browser-bridge
./install/install.sh --with-skills
```

如果你想把 skill 安装到 `~/.claude/skills/` 以外的目录，请使用 `--skills-dir <路径>` 指定。使用 `--no-skills` 可显式跳过 skill 安装。

curl 一键安装默认**不会**安装 skill；如需安装，请使用 `--with-skills`。

### 方案 C：从源码构建（仅贡献者）

普通用户无需执行。开发者请参考下方的 [🛠️ 开发](#-开发) 章节。

---

## 🎯 省 token 设计

模型按 token 付费，上下文窗口是固定预算——噪声是双份成本：自己占用一份，还会挤占会话后面真正需要的信号。Browser Bridge 把省 token 当作设计约束：信息在进入上下文之前就完成筛选。

三个手段由工具强制执行，而不是依赖模型当时的判断：

DOM 操作和所有 Ref 读取必须携带原快照的 **documentId**（CLI `--document-id`、MCP `document_id`、Batch `params.documentId`）。跳转后先重新观察。请同步升级客户端和扩展。

1. **观测先行，或者直接用你已经知道的东西**。`snapshot` 只返回观察结果：默认是交互树（`--filter interactive`），`--filter full` 则带上文本段与结构容器。而一条已被验证的读取策略可以直接执行——按 recall id，或按策略存下来的结构化选择器——不必先观察页面。只有 recall id 携带策略的范围：扩展会在读之前复核 host、path 与 landmark 掩码，对不上就拒绝。单独发出的存储选择器是一次普通读取——仍然限定在那个选择器、绝不扩大成整页，但不按它被学到时的视图复核。
2. **定向读容器**。跟随 `@eN` 引用，或错误信息里给出的候选容器，只对装着信号的那一小块 `get_text`；渲染文本还会跳过隐藏子树和脚本样式。
3. **上限兜底**。超过十万字符的结果在进入上下文前就被拒绝，拒绝信息附带精确字符数——失败的 dump 本身也在教模型读得更窄。

2026-09-15 在登录态真实 Chrome 上实测（字符口径为 JS String.length）：

| 页面 | 整页 HTML | 任务所需信号 | 信噪比 | snapshot 成本 |
|---|---|---|---|---|
| 东财文章页 | 169,318 | 正文 2,318 | 1:73 | 8,154 |
| GitHub notifications | 303,176 | 通知列表 364 | 1:833 | 3,312 |
| Gmail 收件箱 | 324,078 | 邮件列表 546 | 1:594 | 2,982 |

三个页面的整页 HTML 全部超过十万字符上限，会在进入上下文前被拒——信号只占原始页面的 0.1%–1.4%。筛选本身是有损的，但页面始终活在浏览器里：被筛掉的内容随时可以用更细的粒度重读，或通过逃生舱拿原始 HTML。

完整原理——整页 dump 为什么必然失败、虚拟列表如何扭曲 DOM、两种反复出现的失败读取模式——见 [docs/saving-tokens.md](docs/saving-tokens.md)。

---

## 🖥️ 通过 CLI 使用

`bridge` CLI 通过 WebSocket 服务端控制已连接的 Chrome 实例。

### 全局选项

```bash
bridge --browser <browser-id> [options] <command>
```

| 选项 | 说明 | 默认值 |
|---|---|---|
| `--browser <id>` | 目标浏览器实例（大多数命令必需） | — |
| `--tab <id>` | 目标标签页 id（所有页面级命令必需） | `0` |
| `--server <url>` | WebSocket 服务端地址 | `ws://localhost:3001` |
| `--timeout <ms>` | 命令超时时间 | `10000` |
| `--json` | 输出结构化 JSON | — |

### 常用命令

```bash
# 服务管理
bridge service up
bridge service down
bridge service status
bridge browser:list

# 标签页管理
bridge --browser <browser-id> tab:new https://github.com
bridge --browser <browser-id> tab:list
bridge --browser <browser-id> tab:switch <tab-id>
bridge --browser <browser-id> tab:close <tab-id>

# 页面导航与交互
bridge --browser <browser-id> --tab <tab-id> navigate https://github.com
bridge --browser <browser-id> --tab <tab-id> snapshot
bridge --browser <browser-id> --tab <tab-id> --document-id <snapshot-id> click "button.login"
bridge --browser <browser-id> --tab <tab-id> --document-id <snapshot-id> type "input#search" "browser bridge"
bridge --browser <browser-id> --tab <tab-id> gettext "h1"
bridge --browser <browser-id> --tab <tab-id> snapshot
bridge --browser <browser-id> --tab <tab-id> screenshot

# 已学习的读取策略
bridge memory list
bridge memory show <host> [url]
bridge memory search <host> [url] [query]
```

### 批量命令：一次往返，多条命令

把 N 条互不依赖的命令装进一个信封发出去。它们按顺序执行、共享**一个预算**
（默认 30 秒），一次回来 N 个结果：

```bash
bridge --browser <browser-id> --timeout 30000 batch '[
  {"command":"navigate","tabId":12345,"params":{"url":"https://github.com"}},
  {"command":"snapshot","tabId":12345,"params":{"filter":"interactive"}},
  {"command":"gettext","tabId":12345,"params":{"selector":"h1"}}]'
```

一个批次最多 20 条命令；`tab:new`、`tab:close` 和嵌套批次会被整批拒绝。
大到回不来的结果会落盘而不是报错——用 `bridge batches ls` /
`bridge batches rm` 查看和清理。

它买到的是**更少的 agent 往返**，不是更快的桥。用法和性能测量见
[批量命令](docs/batch-commands.md)。

### 示例工作流

```bash
# 1. 启动服务并查看已连接的浏览器
bridge service up
bridge browser:list

# 2. 打开一个标签页并记录它的 id
bridge --browser <browser-id> tab:new https://news.ycombinator.com
# => {"tabId": 12345, ...}

# 3. 显式操作该标签页
bridge --browser <browser-id> --tab 12345 gettext "a.title"
bridge --browser <browser-id> --tab 12345 snapshot
bridge --browser <browser-id> --tab 12345 --document-id <snapshot-id> click "a.title"
bridge --browser <browser-id> --tab 12345 wait:navigation
```

完整命令列表请运行 `bridge --help` 查看。

---

## 🧠 自我学习

Agent 会在同一个站点上反复踩同样的坑。促成这个功能的失败是真实发生的：一个 Agent 操作 Gmail 时，猜了一堆并不存在的选择器，耗掉几十个来回，下次再来还会重来一遍。这个功能让第二次访问比第一次更便宜。

一切发生在控制层。它学到的东西只有一种：**读取策略**——一条有范围的、可复用的读取（要跑的命令、它服务的用途、以及它成立所需的结构条件），归属于一个**页面视图**：host 加 path，查询串与 fragment 都被丢掉。`/orders/12345` 与 `/orders/12346` 是两个不同的视图，各自学习。

记忆**只按需拉取**。Agent 落到一个此前学过的 host 上时，落地结果只带一行指针——绝不携带知识本身：

```
memory: mail.example.com has 2 learned read strategies — pull them with memory_show(host="mail.example.com"). The conditions they list are unverified until they match the page.
```

Agent 再用自己观察到的 url 去拉：

```bash
bridge memory show mail.example.com https://mail.example.com/mail/u/0/#inbox
```

拿回每条策略的用途、状态、结构条件、最后一次被采用的时间，以及要跑的命令：

```
learned read strategies for /mail/u/0 (host mail.example.com) — conditions are unverified: nothing here was checked against a page.
  - [verified] Read the first email's subject. snapshot tr[role="row"]
      conditions (unverified): path=/mail/u/0 landmarks=list,row
      last adopted: 2026-09-15 08:41:02
```

在依赖它之前，有几件事值得知道：

- **它是假设，不是命令。** 拉取只读存储，不拿页面做任何核对。在 recall-id 路径上，条件会在执行时复核，对不上就拒绝这次读取，而且绝不退化成整页读取；单独发出的存储选择器没有这层复核。观察页面才是兜底。
- **你的浏览内容不会被明文记录。** 记录是结构化的：命令、用途，以及页面的形状（path 与 landmark 掩码）。没有页面文本，没有页面标题，没有输入内容，查询串也没有——URL 只保留 scheme、host 和 path，选择器只保留其形状，所以
  `[data-message-subject="Standup notes"]` 被记录为
  `[data-message-subject=…]`。这是一个真实的取舍，而且方向是对的：
  「data-message-subject 选择器在这里解析不了」才是那条经验，而它对下一封邮件同样成立，字面量却不会。
- **有一处确实会带上页面的字。** 快照能寻址的控件的*可访问名*——链接或按钮的标签——会留在 trace 里（`stream.jsonl` 中记录的 `page` 摘要），截断到 40 个字符，因为名字才是「这条记录说的是哪个控件」的依据。正文、页面标题和输入内容都不会。
- **策略只由证据生成。** 它需要一次显式的读取结果上报——
  `bridge memory feedback <operation-id> success --purpose "Read the first email's subject."`——所以没人上报过成功的 host 不会有策略。
- **策略只做最小的老化。** 每条都记着自己最后一次被召回并采用的时间，拉取时会显示。某个 host 达到上限时，淘汰的是最久没被采用的那条，而不是拒绝新的策略。沉默不会降级一条已验证的策略：没人用，并不等于它是错的。
- **删掉该 host 的存储文件或整个 `data/` 目录即可退出。** 存储是 `~/.browser-bridge/data/` 下的纯文件，永远不上传。

```bash
bridge memory list                    # 有策略的全部 host
bridge memory show mail.example.com   # 拉取：Agent 在这里能学到什么
bridge memory show mail.example.com --raw   # 同一次拉取，JSON 形式
bridge memory history mail.example.com # 改了什么，为什么
bridge memory rm mail.example.com     # 忘掉一个站点
```

整理过的知识与机器的策略并存：`browser-bridge-memory` skill 让 Agent 记录策略学不到的东西——*为什么*这些步骤要按这个顺序、哪个横幅要先关掉——以每 host 的**站点指南**形式存在（`~/.browser-bridge/data/guides/<host>.md`），并把已经固定的流程固化成可重放的**例程**
（`~/.browser-bridge/data/routines/<host>/`）。指南和例程只在人类明确要求时写入，绝不自动生成（ADR-0028）。

### 它真的有用吗？

`bridge memory bench` 用两半来度量，各自回答不同的问题。

```bash
# 确定性：一个与真实页面难度相当的合成页面，跑真实的控制层。每次结果相同。
bridge memory bench run

# 实测：你在 Agent 里跑一个任务，回填一行。调用数与失败数
# 从 trace 里读出——不是手工数的。
bridge memory bench record --host news.google.com \
  --task "find todays top story" --ok --strategy used
bridge memory bench report
```

历史上 fixture 的基线——在四个像样容器的页面上，每个任务省下大约两次调用，外加失败列表挡掉一次被拒的调用——度量的是已经不复存在的卡片分层，所以作为数字它已经作废（ADR-0064）。fixture 仍然能回答的是机制本身是否成立；策略这条路另有自己的证据，在 `docs/evidence/memory/` 下的 Gmail 盲测里，那份证据并不覆盖被删掉的那些分层。今天它打印出的任何数字，都应当当作机制检查，而不是对你 Agent 的承诺。这些决策见 [ADR-0018](docs/adr/0018-structural-trace.md) 至
[ADR-0022](docs/adr/0022-optional-model-call-for-compression.md)，构建与度量它们所带来的改变见
[ADR-0023](docs/adr/0023-a-card-carries-no-handles.md)、
[ADR-0024](docs/adr/0024-site-card-as-implemented.md) 和
[ADR-0025](docs/adr/0025-what-the-baseline-taught.md)；recall 如何抵达 CLI 路径、以及整理过的知识如何与机器的策略并存见
[ADR-0027](docs/adr/0027-the-cli-recalls-by-pull.md) 至
[ADR-0029](docs/adr/0029-crystallization-starts-as-cli-scripts.md)；而今天成立的形态——快照只负责观察，记忆只按需拉取，机器学到的东西只剩读取策略这一种——见
[ADR-0064](docs/adr/0064-snapshot-observes-and-memory-is-pulled.md)——此处的决策记录只增不改，修正会落到新文件，而不是被它修正的那个文件里。
[docs/adr/README.md](docs/adr/README.md) 有完整索引。

---

## 🤖 通过 MCP 使用

Browser Bridge 在 `bridge-core` 进程内同时暴露了一个 [Streamable HTTP MCP server](docs/mcp-setup.md)（默认端口 3003）。启动 `bridge service up`（或 `bun run dev:core`）后，在任何支持 Streamable HTTP 的 MCP 客户端中添加 `http://localhost:3003/mcp` 即可。

### 启动 MCP server

```bash
bridge service up
```

MCP 端点地址为 `http://localhost:3003/mcp`。

### 配置 MCP 客户端

任何支持 Streamable HTTP 的 MCP 客户端都可以连接 Browser Bridge。在客户端的 `mcpServers` 配置中添加如下服务条目即可：

```json
{
  "mcpServers": {
    "browser-bridge": {
      "transport": "streamableHttp",
      "url": "http://localhost:3003/mcp"
    }
  }
}
```

具体写入哪个文件取决于你使用的客户端：

| 客户端 | 配置文件位置 |
|---|---|
| **Claude Desktop** | `claude_desktop_config.json` |
| **Claude Code** | 项目级 `.claude/mcp.json` 或用户级 `~/.claude/mcp.json` |
| **Cursor** | Cursor MCP 设置，通常为 `.cursor/mcp.json` |
| **Codex (OpenAI)** | `~/.codex/config.json` 中的 `mcpServers` |
| **Cline / Windsurf / 其他** | 各客户端自身的 MCP server 设置，JSON 结构相同 |


---

## 🏗️ 架构

```
┌─────────────┐                              ┌─────────────────┐
│  CLI / MCP   │ ───▶  bridge-core  ────▶  │  Chrome         │
│             │       （单进程：               │  Extension      │
└─────────────┘       3001 控制平面，          └─────────────────┘
                     3002 扩展，
                     3003 MCP）
```

| 层级 | 组件 | 职责 |
|------|------|------|
| 接入适配器 | CLI / MCP | 面向 Agent 的入口，都连接到 bridge-core，见 `CONTEXT.md`。 |
| 控制平面 | bridge-core | 单进程监听 3001（WebSocket）/ 3002（扩展）/ 3003（MCP）三个回环端口。 |
| 浏览器 | Chrome Extension | 接收消息并执行浏览器操作。 |

完整架构图见 [`docs/architecture-diagram.html`](./docs/architecture-diagram.html)。

---

## 🛠️ 开发

> 以下步骤仅适用于贡献者/开发者，终端用户无需安装 `bun` 或 `git`。

在仓库根目录使用 `./scripts/bun.sh`，即可运行 [`.bun-version`](.bun-version) 中固定的 Bun 版本。CI 也读取同一个文件。

```bash
# 1. 安装依赖
./scripts/bun.sh install

# 2. 启动控制平面（bridge serve:CLI/WebSocket/MCP 控制平面 + 扩展桥接）
./scripts/bun.sh run dev:core

# 3. 另一个终端构建扩展
./scripts/bun.sh run dev:extension

# 4. 在 Chrome 中加载 apps/extension/dist/ 作为解压扩展

# 5. 运行 CLI
./scripts/bun.sh run cli
```

---

## 📂 项目结构

```
Browser-Bridge/
├── apps/
│   ├── bridge-core/    # 单一 Go 二进制：cmd/bridge（CLI + 隐藏的 serve 控制平面），internal/{app,cli,core,http,ws}
│   └── extension/      # Chrome 扩展（Manifest V3，Vite）
├── packages/
│   └── shared/         # 共享常量与工具
├── install/            # 一键安装脚本
└── docs/               # 架构图与指南
```

---

## 🧰 技术栈

- **控制面与 CLI 运行时**：Go 1.27（`apps/bridge-core`，单一 `bridge` 二进制，见 ADR-0012 与 ADR-0013）
- **扩展运行时与包管理**：<a href="https://bun.sh" target="_blank">Bun</a>
- **扩展构建**：Vite + Manifest V3
- **通信协议**：WebSocket
- **类型检查**：TypeScript（strict）
- **代码规范**：Biome + gofmt + golangci-lint
- **测试**：Bun test runner + `go test` + Bats（安装脚本）

---

## 🛡️ 安全

Browser Bridge 驱动的是你日常已登录的浏览器，因此安全策略在动作的执行点——扩展内——强制执行，而不是在网络边界。

- **配对通道**：`bridge pair` 生成短时效配对码，在扩展侧边栏中输入后换取 token，用于扩展与 bridge-core（3002）WebSocket 的相互认证（磁盘上只保存 token 的 SHA-256 哈希）。未配对的连接会被拒绝；网页无法调用 bridge-core 的 HTTP API——CORS 仅允许 `chrome-extension://` 来源。
- **仅监听回环**：bridge-core 将三个回环端口（3001 控制平面 / 3002 扩展 / 3003 MCP）全部绑定在 `127.0.0.1`。非本地部署时 WebSocket 控制平面支持 API key 认证（`BRIDGE_API_KEYS`）。
- **单用户、单机器**：威胁模型是一个人、一个浏览器、一台机器。控制平面不会在共用同一服务的用户之间隔离命令/响应（响应会扇出到每个已连接的 CLI，命令路由仅按 browser ID），默认鉴权提供者也只是面向回环的占位实现。二者都是本地单用户定位下已接受的边界——具体代码位置、理由与重新评估标准见 `docs/adr/0016-deferred-security-boundaries.md`。不要将控制平面暴露给多用户或非回环网络；任何此类部署前需重新评估 ADR-0016。
- **工作域策略**（见 `docs/adr/0006`-`0009`）：agent 只在其工作域内静默执行——它自己打开的标签页加上人批准的源。越界命令会立即以机器可读的原因码被拒绝（`origin_not_approved`、`approval_required` 等），并在扩展侧边栏中显示审批卡片；在侧边栏中批准后重试即可。
- **硬拒绝**：浏览器系统页（`chrome://`、`chrome-extension://`、`file:`、`javascript:` 等）和内置黑名单（含 Chrome 网上应用店）一律拒绝且不可批准，agent 无法借此修改浏览器配置。
- **人工接管**：扩展侧边栏中的接管开关开启期间，所有 agent 命令都会被拒绝，直到你释放。
- **敏感动作**：在密码或信用卡输入框中输入、以及表单提交（`type` 带 `submit`）永远需要一次性批准；agent 发起的下载会被暂停待你确认。
- **自动化专用浏览器**（见 [docs/dedicated-automation-browser.md](docs/dedicated-automation-browser.md)）：如果你不希望 agent 靠近你的日常浏览器，可以把 Browser Bridge 指向一个带独立数据目录的独立 Chrome 实例——爆炸半径恰好等于你主动放进去的那些登录态。

---

## 🤝 贡献

欢迎贡献。请先提交 issue 讨论重大变更。

---

## 📄 许可证

[MIT](./LICENSE)

版权所有 (c) 2026 叫我Paul就好。每个随产品分发的源文件都带有这行声明，
所以即使单个文件被单独复制走，MIT 授权依然成立 —— 见 [NOTICE](./NOTICE)。
`bun run check` 会在任何文件丢失它时直接失败。
