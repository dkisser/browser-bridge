# 批量命令工具 · 设计草案

> **状态：已实现，2026-12-11。** 决策记录在
> `docs/adr/0045-a-batch-is-one-round-trip.md`（英文，append-only）。
> 本文不是 ADR，是给评审人看的设计说明；实现与本文不一致的地方，
> 以 ADR 和代码为准，**本文已同步到实现**。
> 本文用中文写，是因为它是给人看的；交给 agent 的文案一律英文 ASCII。
>
> 想知道**怎么用、性能怎么测**，看
> [`batch-commands.md`](./batch-commands.md)；本文是它背后的设计说明与决策依据。

---

## 0. 一句话

让 agent 一次发 N 条**互不依赖**的命令，扩展侧**顺序**执行完**一次返回** N 个结果；
用**时间窗口**防止一条慢命令拖垮整批，用**四态结果**诚实表达"没拿到结果"。

---

## 1. 为什么要做：实测基线

2026-12-11 在本机运行中的 bridge-core（pid 988，Chrome 在线）实测：

| 路径 | p50 | p90 | 说明 |
|---|---|---|---|
| MCP `tools/call tab_list` | 4.7ms | 6.2ms | 无进程启动 |
| MCP `tools/call snapshot` | 15.7ms | 107.8ms | 飞书文档页 |
| CLI `browser:list`（不碰浏览器） | 12.4ms | 14.9ms | **纯进程启动开销** |
| CLI `tab:list` | 17.7ms | 20.4ms | |
| CLI `snapshot`（热） | 21.2ms | 29.4ms | 30 次连续，0 次 >100ms |
| CLI `snapshot`（SW 冷启动后首条） | 71.3ms | — | 40s 空闲后，**+50ms** |
| 扩展 WS 抖动期间的一条命令 | ~10000ms | — | **超时，不是报错** |

21.2ms 的分解：**12.4ms 是 CLI 进程 spawn，5ms 是桥传输 + tabs API，约 11ms 是 DOM 遍历。**

但桥的开销**不是**用户体感的瓶颈。10 步任务里桥总共约 200ms，而 10 次 LLM 推理是
10–30s。**所以"优化桥"要变成"优化任务"，唯一的办法是减少 agent 的轮次。**
批量工具砍掉的正是轮次：15 次往返 → 2 次，省掉 13 轮 LLM 思考（按 1–3s/轮算，
省 13–40s）。

> 这是本文档存在的理由，也是"100 倍"唯一说得通的地方。桥自身开销做 10–50x 是另一件事，
> 见文末"明确不做的事"。

---

## 2. 目标 / 非目标

**目标**

- 一次往返执行 N 条无数据依赖的命令，返回 N 个结果
- 一个批次总预算，到点立即返回，不被单条慢命令拖死
- 每条命令的结果独立表达，不让一条失败拖垮整批
- 保留全部既有安全边界：逐条策略判定、执行点 Takeover 复核、命令结果契约类型

**非目标（本设计明确不做）**

- ❌ 异步 job / 进度轮询 / "处理中"状态（理由见 §6.3）
- ❌ **批次内的并发**——并发归调用端（理由见 §3.3）
- ❌ 同一个 tab 上的并发执行（技术不允许，理由见 §3.3）
- ❌ 撤销已下发的命令（技术不允许，理由见 §6.2）
- ❌ 改动线协议的信封外壳（`Envelope` 结构不变，只加一种 payload）

---

## 3. 核心概念

### 3.1 批次是什么

批次 = **N 条命令 + 一个总预算**。除此之外没有任何隐式状态。

它是一个**普通命令**：走同一条 `HandleInboundCommand` 路径、同一条路由、同一个响应信封。
`command` 字段取 `"batch"`。

### 3.2 数据依赖判据：什么能进同一批

**判据：后面的命令的参数，能不能在批次开始前就写死？**

| | 例子 | 原因 |
|---|---|---|
| ✅ 同批 | `navigate A → wait A → snapshot A → gettext A` | 同一条流程，互不依赖 |
| ✅ 同批 | `gettext "h1" → gettext "h2" → gettext "h3"` | 三个独立读取 |
| ❌ 不同批 | `snapshot → click(@e12) → type(@e12, "…")` | 第 2 条的 selector 来自第 1 条的结果 |

这正是 `@eN` ref 机制存在的意义：它让"先快照再按 ref 操作"可以拆成**两批**，
而不是一次往返解决。批次不是用来消灭依赖的，是用来消灭**无依赖**部分的往返。

### 3.3 执行方式：只有一种，并发归调用端

批次**只有一种执行方式：顺序执行**。本设计**不做**批内并发（`parallel` 模式已移除）。

理由：**并发本身已经是调用端的能力，批次再包一层没有收益。**

- 扩展侧本来就支持并发：`ws_command` 每条消息各自起一个独立的 `handleCommand`
  promise（`background.ts:1261-1287`），没有全局串行化
- 路由器侧也支持：`inboundByID` 按信封 id 索引，多条命令可以同时在飞
- MCP 侧：每个 `tools/call` 是独立的 HTTP 请求，由独立的 goroutine 处理

所以想并发，**调用端直接并发发多条单命令**就行，不需要批次来表达。
批次要做的是**减少往返次数**，不是提高并发度——两件事。

⚠️ **同一个 tab 上不能并发。** `content.ts:542` 每条消息起一个独立 promise，
两个命令进同一个 content script 会**交错执行 DOM 操作**；`wait:element`
（`content.ts:501-534`）那种长 promise 会和后续命令串在一起。
这条约束对单条命令的并发同样成立，与批次无关。

### 3.4 tabId 是 Chrome 分配的，不是我们的自增 ID

`tab:new` 走 `chrome.tabs.create()`，返回的 `newTab.id` 就是 Chrome 自己的 tab id
（`background.ts:619`）；`tab:close` 走 `chrome.tabs.remove(params.tabId)`。
**我们没有自己的 tab id 空间**——`tab:list` 返回的那些大整数（1598559493 这种）
全是 Chrome 的。

这带来三条对批量的硬约束（也就是下面「批次里禁止 `tab:new` / `tab:close`」的理由）：

1. **`tab:new` 的 id 是执行完才知道的**，批内后面的命令引用不了它——
   要在新建的 tab 上操作，只能放到下一批。
2. **`tab:close` 会让 tab 集合变小，而 Chrome 会复用 id。**
   `router.go` 的 `hostAfter` 注释里已经记着这件事（"Chrome reuses ids"）：
   关掉的 tab 的 id 可能被后来新建的 tab 顶替。所以一个"先关 123、再开新 tab"的批次，
   有可能拿到**同一个 id 123**——批内后续命令如果引用了 123，就打到了一个
   语义上完全不同的 tab 上。
3. **`tab:switch` 改的是浏览器级状态**，批内顺序敏感（这条本来就被 §3.2 的
   数据依赖判据管住了）。

结论：**批次里禁止 `tab:new` 和 `tab:close`**（已决议）。

校验放在**路由器**——`Router.HandleInboundCommand` 是两条入口唯一的汇聚点：

- MCP 路径：`http/command.go:102` → `s.router.HandleInboundCommand(...)`
- CLI 路径：`ws/inbound.go:258` → `s.router.HandleInboundCommand(...)`

所以在路由器里校验一次，两条入口都覆盖；放在 MCP 层则会漏掉 CLI。
命中就整批拒绝并报清楚是哪一条，不在扩展侧执行到一半才发现。

> 为什么禁：`tab:new` 的 id 执行完才知道，批内引用不了；
> `tab:close` 之后 Chrome 会复用 id，一个"先关 123 再开新 tab"的批次
> 可能拿到同一个 123，后续引用就打到了一个语义上完全不同的 tab 上。
> 两条都属于"批次这个概念解决不了、只能交给调用方分批做"的问题。

---

## 4. 线协议

### 4.1 请求

`CommandPayload` 的形状不变（`{command, tabId, params}`），只是 `command` 取 `"batch"`：

```jsonc
{
  "id": "<batch-envelope-id>",
  "type": "command",
  "browserId": "b-6e3ea4a5",
  "timeoutMs": 30500,          // = budgetMs + InPageTimeoutSlack
  "payload": {
    "command": "batch",
    "tabId": 0,
    "params": {
      "budgetMs": 30000,          // 批次总预算，默认 30000
      "commands": [
        { "command": "navigate", "tabId": 123, "params": { "url": "https://a.com" } },
        { "command": "snapshot", "tabId": 123, "params": { "filter": "interactive" } }
      ]
    }
  }
}
```

`timeoutMs`（信封上已有的字段）= `budgetMs + InPageTimeoutSlack`，
保证路由层的 TTL 兜底不会先于批次到期——这与现有单条命令的约定一致。

**没有 `mode` 字段**——只有一种执行方式。

**成员的目标 tab 在成员的 `tabId` 上**，和单条命令一致。但有两个命令例外：
`tab:switch` 与 `tab:close` 在线上是从 `params.tabId` 读目标的（CLI 与 MCP 层
都把目标同时写进信封的 `tabId` 和 `params.tabId`，这两条命令读后者）。
所以批里写 `tab:switch` 时，扩展会把成员的 `tabId` 补进 `params.tabId`——
显式写了 `params.tabId` 的调用方仍然优先。

> 这不是可有可无的细节。补之前，批里的 `tab:switch` 读到的是空目标，
> 于是它去动**当时正活动着的那个标签页**，并且对没碰过的标签页报成功——
> 一条静默打错目标的命令。回归测试钉住了这条
> （`apps/extension/tests/batch-command.test.ts`）。

### 4.2 响应

**一次响应**，载荷是数组：

```jsonc
{
  "status": "ok",
  "data": {
    "completed": 2,
    "errored": 0,
    "timedOut": 0,
    "notStarted": 1,
    "results": [
      { "index": 0, "command": "navigate", "tabId": 123, "state": "ok",    "data": { "url": "…", "title": "…" } },
      { "index": 1, "command": "snapshot", "tabId": 123, "state": "ok",    "data": { "snapshot": "…", "truncated": false } },
      { "index": 2, "command": "gethtml",  "tabId": 123, "state": "stored",
        "sizeChars": 143000,
        "file": "/Users/x/.browser-bridge/data/batches/abc123-2.json" },
      { "index": 3, "command": "click",    "tabId": 123, "state": "error", "errCode": "batch_timeout",
        "message": "batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying." }
    ]
  }
}
```

`state` 取值：`ok`（成功）、`error`（失败，带 `errCode`）、
`stored`（成功但结果太大、已落盘，字段 `file` + `sizeChars`）、
`not_started`（没派发出去）。

顶层计数是给 agent 快速判断用的，而且**加起来 = N**：

| 计数 | 含义 |
|---|---|
| `completed` | 成功拿到结果的条数 |
| `errored` | 命令自己失败的条数（选择器找不到之类，扩展给了诊断） |
| `timedOut` | `batch_timeout` 的条数 |
| `notStarted` | 没派发出去的条数（预算耗尽） |
| `stored` | 成功但结果太大、已落盘的条数（不进上下文，字段是 `file`） |

### 4.3 类型落点（按 ADR-0044 的三处约定）

| 位置 | 内容 |
|---|---|
| `packages/shared/src/types.ts` | `BatchParams` / `BatchResult` / `BatchCommandResult`；`CommandResultMap` 加 `batch` |
| `apps/bridge-core/internal/core/wire.go` | Go 侧手维护副本（ADR-0044：不生成，手维护 + 测试对齐） |
| `apps/bridge-core/internal/http/testdata/tools_list_ts.json` | 工具数 24 → 26（`batch` + `batch_cleanup`） |

### 4.4 条数上限：20

**一个批次最多 20 条命令。**

超限时**不静默截断**：整批拒绝并报清楚（`batch has 73 commands, limit is 20`）。
静默截断会让 agent 以为剩下的都执行了。

校验放在**路由器**——`Router.HandleInboundCommand` 是两条入口唯一的汇聚点
（MCP 走 `http/command.go:102`，CLI 走 `ws/inbound.go:258`），
所以校验一次两条入口都覆盖。

### 4.5 结果呈现：小标题 + 大结果落盘

#### 4.5.1 呈现格式

agent 看到的是**分段文本**，不是一个 JSON 数组——数组要 agent 自己拆，
分段文本它直接读：

```
[1] navigate (tab 123) -> ok
  {
    "url": "https://a.com",
    "title": "A"
  }

[2] snapshot (tab 123) -> ok
  {
    "snapshot": "…",
    "truncated": false,
    "nodes_total": 5
  }

[3] click (tab 123) -> failed: batch timeout
  batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying.

Batch summary: 2 ok | 0 failed | 1 timed out | 0 not started | 0 stored
```

> 呈现文本是**英文 ASCII**：仓库里所有交给 agent 的文案都是英文，
> 中文只出现在给人看的文档和注释里。小标题用 `->` 而不是 `→`，
> JSON 块整体缩进两格——与单条命令的 `indentJSON` 输出一致
> （现在是 `core.IndentJSON`，`core/jsonfmt.go`）。

每条一个小标题（序号 + 命令名 + tab），命令自己的结果用 JSON 块跟在下面——
与单条命令现在的 `indentJSON` 输出一致（`core/jsonfmt.go`），
agent 不需要学第二种格式。

末尾的汇总行按**五个互斥的桶**数，所以五个数加起来 = N：

| 桶 | 含义 |
|---|---|
| `ok` | 成功，结果在响应里 |
| `failed` | 命令自己失败（`errored`） |
| `timed out` | `batch_timeout` |
| `not started` | 没派发出去 |
| `stored` | 成功但结果太大、已落盘 |

`stored` **不**同时算进 `ok`：落盘的那条结果没有回到响应里，
两个桶重复计一次会让汇总数比批次本身还多。

#### 4.5.2 太大不报错：落盘 + 指针

**呈现上限 100K 字符**（UTF-16 码元，和单条读共用 `utf16Length`，
`tools_data.go:38-50`，对齐 JS 的 `String.length`）。超限的处置是
**落盘 + 给指针**，不是报错：

```
[3] gethtml (tab 123) -> too large, saved to a file
  Result is 143K, past the 100K limit for one response.
  Full content: /Users/x/.browser-bridge/data/batches/abc123-2.json
  You can also re-read this one with a narrower selector.
```

**两条出路都给**：

- **有 shell 的 agent**（CLI、Claude Code）直接读那个文件，`grep`/`jq` 精确取
- **没有 shell 的 MCP 客户端**用更窄的 selector 重读

**为什么不报错**：这条命令其实成功了，只是结果太大进不了上下文窗口。
报成错误会让 agent 去"重试"一个已经成功的读取——那是纯粹的浪费，
而且像 `click` 那样有副作用的命令，重试等于点第二次。

⚠️ **这条规则的前提是线扛得住 100K。** coder/websocket 的默认读上限是 32 KiB，
超过就断连——而断连的表现是"命令超时"，日志里什么也看不出来（路由器不打日志）。
于是「超限结果落盘」这条路径在真实环境里**根本走不到**：结果在到达控制面之前
就把连接弄断了。读上限已抬到 8 MiB（`internal/ws/wsconn.go`），
回归测试在 `internal/ws/readlimit_test.go`。

落盘规则：

- 路径：`$BB_HOME/data/batches/<batchEnvelopeId>-<index>.json`（每条一个文件）
- 批次 id 复用同一个 envelope id，重试同一批会覆盖同名文件
- **不自动清理**：文件留在磁盘上，什么时候删、删哪些由用户自己决定

**清理：做成显式的删除命令，不做自动淘汰**

自动淘汰（保留最近 N 个批次、超了按时间删）被否掉了：它会在用户没预期的时候
删掉一份 agent 可能还要回查的结果。改成把删除做成入口——想删的时候自己删，
删什么、删多少都在用户自己的命令里。

CLI（本地命令，不经过路由器和扩展；模板是 `bridge memory rm <host>`）：

```bash
bridge batches ls              # 列出批次结果文件：id、条数、字节数、mtime
bridge batches rm <batchId>    # 删掉一个批次的全部文件
bridge batches rm --all        # 全删
```

MCP（daemon 本地工具，不上线路协议；模板是 `memory_list` / `memory_show`）：
工具名 `batch_cleanup`，入参 `{ batchId?: string, all?: boolean }`——
都不给就只列不删，给 `batchId` 删那一个，给 `all: true` 全删。
返回 `{ batches: [...], deletedFiles: n, freedBytes: n }`。

两者的分工：CLI 侧直接操作 `$BB_HOME/data`（和 `bridge memory rm` 一样是本地操作），
MCP 侧在 daemon 进程内做同样的事——MCP 客户端不一定有 shell，而
"没有 shell 就读不了落盘结果"正是上一段承认的那个前提。

**安全约束**：

- 只删 `data/batches/` 下的 `<batchId>-<index>.json`，不碰 `data/` 里的
  cards / guides / routines（ADR-0017 的 `data/` 契约不变）
- `batchId` 只允许字母数字和 `-`，拒绝 `..`、`/` 和任何路径分隔符——防路径穿越
- 两条删除路径匹配的是同一批文件（`<batchId>-` 前缀 **且** `.json` 后缀），
  所以按 id 删除不会带走一个恰好叫 `<batchId>-xxx.txt` 的文件
- **数据目录为空时拒绝操作**：空目录会让 `batches` 变成相对路径，
  清理就会删到守护进程的工作目录里去——配置错了要说出来，不是换个地方动手
- `bridge service uninstall --purge` 仍然整体清掉 `data/`（ADR-0017 不变）

#### 4.5.3 执行预算和呈现上限是两个独立的闸门

| 闸门 | 管什么 | 超了怎么办 |
|---|---|---|
| **30s 执行预算**（§5） | 命令**跑多久** | 还在跑的标 `batch_timeout`，没派的标 `not_started` |
| **100K 呈现上限**（§4.5.2） | **多少进上下文窗口** | 超出的落盘，响应里给指针 |

**执行不会因为呈现上限而停止**——结果有地方去了，命令该跑完就跑完。

> 早期草稿是"累计到 100K 就停止派发后面的"，那会让"已经发生的副作用"
> 和"被丢掉的执行"混在一起，agent 看到的是一半做完一半没做的批次。
> 落盘方案没有这个问题：命令全跑完，只是超大的那部分不进上下文。

#### 4.5.4 不做分页

**这个项目没有分页，也不该给批次做分页。**

- 现状：唯一的尺寸机制是单条读结果的 100K 硬上限，超了**拒绝**并让调用方
  用 selector 读窄一点（`tools_data.go:23`、`tools_data.go:113`）。它不是分页。
- 内存分页要代价：daemon 得为这批结果保持一份**比请求活得久**的状态
  （谁负责回收？agent 重连了还算不算数？），而且 agent 要多几次往返才拿得全——
  **这正好抵消掉批量的全部意义**。那实质上就是"job handle + 轮询"那套协议面
  （§6.3），不是一个参数。

落盘方案和内存分页是两回事：文件在磁盘上，daemon 不持有它，
agent 用自己的工具去读——桥这边没有需要回收的状态。

## 5. 时间窗口与预算

### 5.1 复用现成的 deadline 机制

这个项目的 deadline **已经四层打通**，批次不需要重新发明：

| 层 | 现有机制 |
|---|---|
| schema | `timeout_ms`，100–120000ms（`schemas.go:54`） |
| MCP | `transportTimeout`（`tools.go:535-540`）：wait 类用「页面内预算 + 500ms 松弛」，其余用调用方的 timeout |
| 路由器 | `WithRouteDeadline` 把同一 deadline 交给 TTL 兜底，保证兜底不先于调用方到期 |
| 扩展/页面 | 预算下发到页面内，让**最内层的拒绝先于外层的放弃**（`InPageTimeoutSlack`，`wire.go:48`） |

批次只需在其上再加一个**总预算**。

### 5.2 预算规则

**默认总预算 B = 30000ms（30s）。**

理由：打开页面天生就慢（`navigate` 要等 `waitForTabComplete`），
而页面打开之后的操作通常很快。所以默认给一个能容下一次页面加载的窗口。

```
B = 调用方给的 timeout_ms（没给就用 30000）
```

> ⚠️ 早期草稿里还有一项 `min(B, Σ 每条命令各自的 timeout_ms)`，**已去掉**——
> 那是错的：5 条命令各自只要 1s 时，Σ = 5s 会把批次预算压到 5s，
> 即使调用方明确给了 30s。Σ 描述的是"这批活儿大概要多久"，
> 不是"调用方愿意等多久"——后者才是预算该反映的东西。

⚠️ **两个入口的全局默认都是 10s，批次的 30s 必须能盖过它们**：

| 入口 | 全局默认 | 批次怎么拿到 30s |
|---|---|---|
| MCP | `s.defaultTimeout` = 10s（`tools.go:54-59`） | 批次执行器**不用**通用 `transportTimeout`，自己算 `budget = timeout_ms ?? 30000`，传输超时 = `budget + slack` |
| CLI | `--timeout` 默认 10000（`cli.go:47`） | `bridge batch` 在 `--timeout` **未被显式指定**时用 30000；指定了就用指定值。传输超时沿用 `cliTransportTimeout`（取 max，`send.go:99-106`） |

（`cmd.Flags().Changed("timeout")` 这个判断在 CLI 里已有先例：`--max-chars` 就是这么处理的，
见 `send.go:460`。）

还有一处必须注意：**路由器默认的 TTL 兜底也是 30s**
（`defaultRouteTTL`，`router.go:23`），和批次预算一样长。
批次必须走 `WithRouteDeadline` 把兜底抬到 `budget + 1s`——
这正是那个函数存在的理由（`router.go:176`）。
MCP 路径的 `sendCommand` 已经这么做了（`command.go:102`）。

**派发时逐条递减**——这是唯一容易做错的地方：

```
remaining = B
for each command:
    if remaining < MIN_BUDGET:  → 该命令标记 not_started，剩余全部 not_started，break
    effective = min(命令自己声明的页内预算, remaining - InPageTimeoutSlack)
    dispatch(command, deadline = remaining, params.timeout = effective)
    remaining -= elapsed(command)
```

如果每条命令各自带完整 timeout，等于**没有总窗口**：第一条 `navigate` 吃掉 30s，
后面 4 条还各带 30s，批次总时长 150s。必须递减。

⚠️ **夹紧后的值不能是 0。** 0 在下游是 falsy，`(params.timeout as number) || 10000`
会把它当成"没声明 timeout"，命令于是回退到自己的默认（`wait:element` 10s、
`navigate` 30s）继续跑——比批次预算还长，正好把夹紧想做的事（最内层的拒绝先于
外层的放弃）做反了。所以下限取 1：`Math.max(1, remaining - InPageTimeoutSlack)`。

⚠️ **夹 `effective` 这一步很关键。** `navigate` 和 `wait:*` 带的是**页内预算**
（`params.timeout`），扩展拿它在页面里自己超时（`background.ts:534`）。
如果这个值大于剩余预算，批次会先到点，命令就落进 `batch_timeout`（结果未知），
而不是 `error` + 扩展自己的诊断（`Element not found within Nms: …`）。
夹住之后，最内层的拒绝先于外层的放弃——这正是 `InPageTimeoutSlack`
当初存在的理由（`wire.go:34-48`）。

`MIN_BUDGET` 取 100ms（下限和 schema 的 `timeout_ms` 最小值一致）——
否则最后几条会在还没派发时就已经超时。

这道下限在**三个地方**都有：

- MCP：schema 的 `timeout_ms` 最小值就是 100，SDK 按 schema 校验入参，
  小于 100 的预算在到达工具之前就被拒了
- CLI：`--timeout` 没有 schema 兜底，所以 `core.ClampBatchBudget`
  把小于 100 的值抬到 100（`core/batch.go`）
- 扩展：剩余预算不足 100ms 时不再派发，标 `not_started`

### 5.3 到点时的行为

| 情况 | 处理 |
|---|---|
| 预算耗尽，命令还没派发 | 标 `not_started`，不再下发 |
| 预算耗尽，命令已在跑 | 标 `error` + `errCode: "batch_timeout"`，**命令继续在扩展里跑**（没有取消通道），晚到的结果被丢弃（§6.2） |
| 命令自己先超时 | 标 `error`，用命令自己的诊断（`Element not found within Nms: …`） |

---

## 6. 结果状态

### 6.1 四个状态 + 一个专门的错误码

| 状态 | 含义 | agent 能做什么 |
|---|---|---|
| `ok` | 成功，结果在响应里 | 正常用 |
| `stored` | 成功，但结果太大，**已落盘**（字段 `file`） | 用 `file` 里的路径去读，或用更窄的 selector 重读 |
| `error` | 失败，`errCode` 说明原因 | 正常用；`batch_timeout` 的重试安全性看文案（§6.2） |
| `not_started` | **没派发出去**（预算耗尽） | 可以安全重试 |

批次超时时**不给命令一个新状态**，而是给一个 `error` + 一个专门的错误码：

```jsonc
{ "index": 2, "command": "click", "tabId": 123,
  "state": "error",
  "errCode": "batch_timeout",
  "message": "batch timed out; this command may already have taken effect …" }
```

`batch_timeout` 的含义是「**这条命令没在批次预算内完成**」，
不是「这条命令失败了」。这个区分很重要——见 §6.2。

### 6.2 超时的命令，事后还能拿到结果吗？

**不能**，除非引入 job handle + 轮询（§6.3）那套新协议面。

机制上这是定死的：批次提前返回时路由已经清理（响应路径是唯一的清理点，
`router.go:322-323`），扩展那边还在跑的命令晚点回来时**没有路由可投，
会被直接丢弃**。

所以超时命令的归宿是：**标记为 `batch_timeout` 失败，agent 自己重试。**

⚠️ **但"重试"对有的命令安全，对有的不安全**，错误文案必须说清楚：

| 命令 | 重试安全吗 |
|---|---|
| 只读（snapshot / gettext / gethtml / pageinfo / tab:list） | ✅ 安全，重试就是再读一次 |
| navigate / select / scroll / wait:* | ✅ 基本安全（重复导航到同一 URL 无害） |
| **click** | ⚠️ **不安全**——可能已经点下去了，重试会点第二次 |
| **type（尤其带 submit）** | ⚠️ **不安全**——可能已经输入并提交了 |

所以同一个 `batch_timeout` 错误码，**文案分两类**（英文 ASCII，
和仓库里其他交给 agent 的文案一致）：

- 只读/幂等命令 →
  `batch timed out; this command did not complete and can be retried`
- 有副作用的命令（`click` / `type`）→
  `batch timed out; this command may already have taken effect (the click may have
  gone through, a type may have been entered). Confirm the page state before retrying.`

实现里判"有副作用"的是一张命令名单（`SIDE_EFFECT_COMMANDS`，
`apps/extension/src/background.ts`），不是"是不是只读"的推断——
名单里的两条就是会改变页面的那两条。

这不是新增状态，是同一个失败状态下的两种文案——但它是 agent 唯一能知道
"这次重试安不安全"的通道。少了它，「超时失败 + agent 重试」这条链在 click 上
会变成**重复点击**。

### 6.3 为什么不做"处理中"

「处理中」对 agent 几乎没用：它不能安全重试（可能已经点过了），
也不能当失败，agent 拿到基本只能放弃。

而要真正支撑它，得引入 **job handle + 轮询**
（`batch_start` 返回 job id，`batch_status` 轮询增量结果）。
MCP 的 Streamable HTTP 确实有 SSE 的服务器→客户端通道，但客户端不一定消费。

**这也是"超时的命令事后还能不能拿到结果"的唯一解**（§6.2）——
要拿到晚到的结果，就得让 daemon 存着它们并且有个办法取回，那正是这套东西。

那是一整套新协议面（job 生命周期、结果保留时长、agent 重连后能否取回），
工作量约等于批量工具本身。**建议独立立项，不做进这一版。**

### 6.4 失败语义

- **一条失败不停止后续**（默认）：agent 一次拿到全部结果，自己判断，轮次最少
- 批内第一条失败时可选择"遇错即停"（`stopOnError: true`），更像人操作
  —— **这一版没做**：线上协议里没有这个字段，`batch` 的 params 只有
  `budgetMs` 和 `commands`。一条失败不停止后续，是当前唯一的行为。

⚠️ **批量不是原子的。** 如果第 3 条执行时崩了，前 2 条的副作用已经生效
（页面已经被点过了）。这时报"批量失败"是不诚实的——
必须说清"前 2 条已生效，第 3 条起未执行"。

---

## 7. 策略门与 Takeover

### 7.1 策略判定位置不变

`applyPolicyGate`（`background.ts:378`）和 `assertTakeoverUnchanged`
（`background.ts:345`）**留在 Service Worker，逐条执行**。
content script 只是执行器，它不知道策略，也不该知道。

```
SW 收到批次，自己持有顺序执行的循环
  └─ 对每条命令：
       ├─ 判剩余预算（不足 → not_started，剩余全部 not_started）
       ├─ applyPolicyGate（含敏感字段预检）
       │    └─ 被拒 → 该条标 error(denial)，其余照常
       ├─ assertTakeoverUnchanged（在执行点复核，不是下发前）
       ├─ 夹紧该命令自己的页内预算（只夹已声明 timeout 的命令）
       ├─ 执行：
       │    ├─ SW 级命令（navigate / tab:* / pageinfo / screenshot / wait:navigation）
       │    │    └─ SW 自己执行，content script 不参与
       │    └─ DOM 级命令（click / type / snapshot / gettext …）
       │         └─ 一次 IPC 交给 content script 执行
       └─ 把结果记进 results[index]
```

⚠️ **草稿里"一次性把 N 条下发给 content script"是错的，已改。**

理由：`navigate` / `tab:*` / `pageinfo` / `screenshot` / `wait:navigation`
是 **SW 级命令**，content script 执行不了（它们要 `chrome.tabs`、
要导航、要截整页）。一次性下发给 content script 会让混合批次根本跑不起来，
顺序也就无从保证。

所以循环放在 SW 里：**顺序天然正确**、**预算只有一个归属者**、
**每条命令在真正执行的那一点做策略门和 Takeover 复核**。
代价是每条 DOM 命令一次 IPC——相对于省下的 N 次 agent 往返，这是噪声。

同一个 tab 的 content script 在批内只 ensure 一次
（`dispatchToContentScript` 的 `skipEnsure`），所以不是每条都付
`chrome.tabs.get` + ping 的钱。

### 7.2 批内 Takeover 窗口

Takeover 的执行点复核**每条命令一次**，且发生在命令真正执行之前
（`assertTakeoverUnchanged`，`background.ts:345-372`）。
因为循环在 SW 里（§7.1），这个复核落在**每条命令的执行点上**，
而不是"整批下发之前"。

> **用户中途按下 Takeover：正在跑的那一条继续跑完，从下一条开始每一条都被拒。**
>
> 被拒的那条记 `error` + 拒绝原因，其余照常往下走（一条被拒不停止整批，
> §6.4）。没有取消通道，所以**已经跑起来的那一条打断不了**——
> 它可能已经点下去了，那正是 §6.2 分档文案要告诉 agent 的事。

这比草稿里"下发前一次性复核"的做法**更严格**，而且没有多花任何东西：
复核本来就要每条做一次，只是位置不同。

#### "分段下发"是什么意思

草稿里考虑过的替代方案：不是"一次发 N 条"，而是"**分几批发，每批发 M 条**"，
让 Takeover 的粒度变成 M：

```
批次: [c0 c1 c2 c3 c4]   M = 2

SW  判策略(c0,c1) → Takeover 复核 → 下发 [c0,c1]
CS  执行 c0, c1 → 返回
SW  Takeover 复核  ←── 用户的 kill switch 在这里有机会生效
    ├─ 仍有效 → 下发 [c2,c3] → 执行 → 复核 → 下发 [c4] → 执行 → 返回
    └─ 已按下 → 剩余 [c2,c3,c4] 标 not_started，直接返回
```

| M | Takeover 窗口 | 额外 Chrome IPC | 等同于 |
|---|---|---|---|
| 1 | 每条命令 | N | 今天的行为（等于不批量） |
| 2~3 | 一段的执行时间 | ceil(N/M) | 折中 |
| N | 整批 | 1 | 草稿的方案 A |

**结论：不需要分段。** SW 持有循环 + 每条执行点复核，
已经拿到了 M=1 才有的那个粒度——而且是白拿的：
每条命令本来就要过一次策略门，多一次复核不花钱。

分段唯一还剩下的好处是"Takeover 中途触发时，剩余命令是 `not_started`
（干净、可安全重试），而不是 `batch_timeout`（副作用可能已发生）"。
但实现里，被 Takeover 拒掉的那条**记的是拒绝原因**（`error` + denial），
不是 `batch_timeout`——agent 看到的是"这条被拒绝了"，
而 `not_started` 是"这条根本没派发"。两者都不声称副作用没发生，
但拒绝的原因比"超时"更准确。

所以：批次是**逐条可被 Takeover 打断的**，只是没有取消通道，
正在跑的那一条要跑完。

## 8. trace / 记忆链改造

### 8.1 现状

- `pendingCallFrom`（`router.go:597`）从信封里读**一个** command 和**一个** tabId
- `RecordCommand`（`manager.go:292`）按信封 id 记一条"命令"
- `RecordResult`（`manager.go:365`）用 `takeInflight(envelopeID)` 取回参数，
  靠**信封 id** 把"命令"和"结果"两条记录配对

一个批量信封塞 N 条命令，这条链就断了。

### 8.2 改造方案：路由一条，trace N 对

**路由仍然是一条**（`inboundByID` 键 = 批次信封 id，sender 一个），
**但 trace 展开成 N 对**：

- 派发时：路由器对 N 条命令各调一次 `RecordCommand`，
  子 id = `<batchId>#<index>`
- 响应时：扩展一次返回 N 条结果，路由器按**结果数组的位置**拆开，
  对每条调一次 `RecordResult`，用同一个 `<batchId>#<index>` 去配对

> 键用的是**位置**，不是扩展自己报上来的 `index`。两边都用位置，配对才是
> 结构性的；扩展自己报的 index 只是数据（agent 要靠它对齐请求与结果），
> 拿它当键等于把配对押在"扩展一定照我们说的编号"上。

这样 `takeInflight` / `inflight` map（`manager.go:80`）**一行都不用改**，
learner 看到的还是它熟悉的"命令 → 结果"配对。

### 8.3 `batch_timeout` 的记录：比预想的麻烦

批次提前返回时，仍在跑的命令**不会有真实结果**。路由器在返回批次结果时，
为这些命令各写一条**合成结果**（`errCode = "batch_timeout"`），让 trace 里
不出现孤儿。`inflight` map 现在只是给这类孤儿封顶，没有修正它们——
合成记录填上这个洞。

晚到的真实结果会因为路由已清理而被丢弃（`router.go:322-323`），
**这是可接受的**：合成记录已经表达了"批次超时"，晚到的真值对本批没有意义
（agent 已经拿到 `batch_timeout` 并继续往下走了）。

⚠️ **但 `batch_timeout` 不能只是普通的一个 error 码。**
`TraceRecord.Outcome` 是普通 `string`，现有三个常量：
`OutcomeOK` / `OutcomeError` / `OutcomeSoft`（`internal/memory/types.go:58`）——
加一个 `OutcomeTimeout` 在类型上不成问题。**问题在 learner 怎么读它**：

```go
// learn.go:460
if r.Outcome == OutcomeOK {
    consumeSuccess(cur, r, cmd)
} else {
    cur.failures = append(cur.failures, failureOf(r, cmd))
}
```

**非 `ok` 一律进失败桶。** 所以如果 `batch_timeout` 直接落成 `OutcomeError`，
learner 会把它当成一次**失败**——而这条命令可能其实成功了（只是没在预算内回完）。
site card 于是学到"这个命令在这里失败过"，是一条**假教训**，而且会一直留在卡里。
（这正是"超时 ≠ 失败"的另一个理由：它连 trace 层面都不该被当成失败。）

所以 learner 必须改一处：**`batch_timeout` 要被跳过，既不算成功也不算失败。**
（`OutcomeSoft` 走 `else` 分支是有意的——超大读取本来就记为软失败。
`batch_timeout` 不是失败，是"不知道"，两回事。）

✅ **`errCode()` 不用改。** 它对**已经是 code 形态**的值原样透传
（`internal/memory/types.go:624` 的 `isErrorCode` 分支：小写 + 下划线 + 字母数字），
`batch_timeout` 正好是这个形态，所以它会原样落进 `rec.ErrCode`，
不经过"prose 归一化"那几条前缀匹配（`internal/memory/types.go:635-645`）。
**不需要新加一条归一化规则。**

---

## 9. 改动清单

| 文件 | 改什么 | 规模 |
|---|---|---|
| `packages/shared/src/types.ts` | `BatchParams` / `BatchResult` / `BatchCommandResult`；`CommandResultMap` 加 `batch`（`batch_cleanup` 不上线路协议，不进 `CommandType`） | 小 |
| `packages/shared/src/policy.ts` | `'batch'` 归入观察者命令：容器自己不请求权限，成员各自判定 | 小 |
| `apps/extension/src/background.ts` | `handleCommand` 加 `batch` 分支；抽出 `executeCommand`；新增顺序执行循环、预算赛跑（`raceAgainstDeadline`）、逐条策略门与 Takeover 复核 | **大（最复杂）** |
| `apps/extension/src/content-bridge.ts` | `dispatchToContentScript` 加 `skipEnsure`：批内同一个 tab 只 ensure 一次 | 小 |
| `apps/bridge-core/internal/core/wire.go` | Go 侧 wire 副本（`batch` 的 params / 结果形状） | 小 |
| `apps/bridge-core/internal/core/batch.go` | 校验（条数 / 禁命令 / 禁嵌套）、预算夹紧、结果落盘、五个桶的计数、呈现渲染 | 中 |
| `apps/bridge-core/internal/core/jsonfmt.go` | `UTF16Length` / `IndentJSON`——原来的两份拷贝（`tools_data.go` 与批次）合并成一处 | 小 |
| `apps/bridge-core/internal/core/router.go` | 批次校验、trace 展开为 N 对、响应路径改写（落盘 + 计数）、`batch_timeout` 合成结果；顺带修 `SendToExtension` 失败不回错误的老 bug | **中** |
| `apps/bridge-core/internal/http/command.go` | `commandSpec.waitBudget` 改名 `budget`，批次复用为批次总预算 | 小 |
| `apps/bridge-core/internal/http/tools_batch.go` | `batch` 与 `batch_cleanup` 两个工具；预算默认 30s（不走通用 `transportTimeout`） | 中 |
| `apps/bridge-core/internal/http/schemas.go` | `batch` / `batch_cleanup` 的 input schema（`commands` 上限 20） | 小 |
| `apps/bridge-core/internal/http/tools.go` | 注册两个新工具 | 小 |
| `apps/bridge-core/internal/http/mcpserver.go` | `MCPOptions.DataDir`——清理工具要能找到 daemon 写文件的那个目录 | 小 |
| `apps/bridge-core/internal/http/testdata/tools_list_ts.json` | 工具数 24 → 26 | 小 |
| `apps/bridge-core/internal/http/golden_test.go` | 工具数断言 24 → 26（`:45`） | 小 |
| `apps/bridge-core/internal/memory/types.go` | `OutcomeTimeout` / `OutcomeSkipped` | 小 |
| `apps/bridge-core/internal/memory/manager.go` | `batch_timeout` / `not_started` 落成这两个 outcome，而不是 `error` | 小 |
| `apps/bridge-core/internal/memory/learn.go` | **超时与未执行排除在失败桶外**（§8.3） | 小 |
| `apps/bridge-core/internal/cli/batchcmd.go` | `bridge batch`（执行）与 `bridge batches ls/rm`（管理结果文件） | 中 |
| `apps/bridge-core/internal/ws/wsconn.go` / `wsclient.go` | **抬高 WS 读上限**（默认 32 KiB → 8 MiB）：超限结果能落盘，前提是这根线先扛得住它 | 小 |
| `apps/extension/src/offscreen.ts` | **唤醒不再拆掉活着的连接**：SW 每次醒来都让 offscreen 重连，而重连会把命令刚到的那条线关掉，响应因此被丢掉——睡醒后的第一条命令必然超时 | 小 |
| `apps/bridge-core/internal/app/app.go` | 把 `st.DataDir()` 传给 MCP server | 小 |

**CLI 的 `bridge batch` 表面**：命令列表用 **JSON** 传入（已决议，不做文件形式）：

```bash
bridge --browser b-6e3ea4a5 batch '[{"command":"navigate","tabId":123,"params":{"url":"https://a.com"}},
                                     {"command":"snapshot","tabId":123,"params":{"filter":"interactive"}}]'
```

JSON 是唯一能表达"每条命令各自的 command/tabId/params"的载体，
逐个 flag 表达不了。

**顺带要修的既有 bug**（与批量无关，独立修）：

- `router.go:271-290`：`SendToExtension` 返回 false 时只 `removeInbound` 就 return，
  **从不给调用方回错误**。实测中扩展 WS 抖动时，一条命令挂满 10s 超时
  而不是立刻报"浏览器断开"。这既是性能悬崖也是正确性问题。
  > ⚠️ 代码事实是确定的（那段逻辑确实不给回错误）；但**那次实测具体走了哪条路径
  > 是从时间线推断的**——路由器所有错误路径都不打日志（整份 `bridge-core.log` 里
  > `sw_timeout` / `cannot_buffer` / `browser_offline` 出现 0 次），所以无法从日志直接证实。
  > 10s 这个时长反而支持这个推断：只有"完全没回错误"才会让 CLI 烧满自己的
  > `--timeout 10000`；走缓冲路径的话 5s 就会回 `sw_timeout`。
  > **修的时候顺手加一行日志**，让下次不用推断。
  >
  > ⚠️ 而且这是路由器内部**三处丢命令**里唯一一处不回错误的一处——
  > 缓冲重放那条路径就回得很好：`ReplayBufferedCommand`（`router.go:731`）
  > 在 `SendToExtension` 失败时会 `sendError(target, "extension_send_failed", …)`。
  > 所以这不是"要新增一种错误"，而是**把直接发送路径对齐到缓冲路径已有的写法**。

---

## 10. 怎么验证

### 10.1 已经落地的回归测试

| 断言 | 在哪 |
|---|---|
| 条数上限、禁 `tab:new`/`tab:close`/禁嵌套、批次 id 必须是名字 → 整批拒绝且不下发 | `internal/core/router_batch_test.go` |
| 五个桶的计数加起来 = N（`stored` 不重复计入 `ok`） | `internal/core/batch_test.go` |
| 超限结果落盘（文件 0600 / 目录 0700），响应里是 `stored` 不是错误 | `internal/core/batch_test.go`、`router_batch_test.go` |
| 落盘失败 → 记 `error`，不假装成功 | `internal/core/batch_test.go` |
| 批次 id 带 `../` 被拒；全量删除不碰目录里的其它文件 | `internal/core/batch_test.go`、`internal/http/tools_batch_test.go`、`internal/cli/batchcmd_test.go` |
| trace 展开 N 对，键是 `<batchId>#<index>`；`not_started` 不记成失败 | `internal/core/router_batch_test.go` |
| **learner 不把 `batch_timeout` / `not_started` 记成失败**（§8.3） | `internal/memory/batch_test.go` |
| MCP 侧：一条命令带 N 个成员；`timeout_ms` 是批次预算；schema 拒小于 100 的预算和空批次 | `internal/http/tools_batch_test.go` |
| CLI 侧：JSON 传参、默认预算 30s、`--timeout` 生效且被夹紧、渲染分段文本 | `internal/cli/batchcmd_test.go` |
| 扩展侧：顺序执行、预算赛跑、两档超时文案、批内复用 content script | `apps/extension/tests/batch-command.test.ts` |
| WS 读上限：>32 KiB 的请求与响应都能完整通过 | `internal/ws/readlimit_test.go` |
| 端到端：真实控制面 + 协议精确的假扩展，批次跑通、落盘、清理、拒绝 | `apps/bridge-core/e2e/batch_test.go` |
| golden fixture 更新后 `go test` 全绿 | `internal/http/golden_test.go` |

### 10.2 真机验证（已完成）

在隔离环境里跑完了：**独立 daemon（独立 `BB_HOME` + 3101/3102/3103 端口）+
独立 Chrome profile + 真实编译出来的扩展**，不碰用户日常那个浏览器。

> 隔离副本只动了一处：把编译产物里的端口常量从 3001/3002 改到 3101/3102，
> 好让它连隔离 daemon。其余字节与 `bun run install:local` 装出去的那份一致——
> 批次逻辑本身没有被改过。

| 验的东西 | 结果 |
|---|---|
| 三成员批次（`pageinfo` + `gettext` + `gethtml`，SW 级与 DOM 级混排） | `2 ok / 1 failed / 0 timed out / 0 not started / 0 stored` |
| 成员失败 | `failed: command_failed`，带标准的"先看 snapshot"提示 |
| 声明了 timeout 的成员 | 超时被夹到剩余预算（10000ms → 1500ms），**自行失败而不是拖垮整批** |
| 批次级超时 | `failed: batch timeout` + `batch timed out; this command did not complete and can be retried` |
| 有副作用的命令超时 | 同一处换成 `may already have taken effect ... Confirm the page state before retrying.`（`click`/`type` 分档） |
| 预算耗尽后的成员 | `not started` + `Not started: the batch ran out of budget first.` |
| 超大结果 | `too large, saved to a file` + 路径，`stored` 不是错误；文件 0600、目录 0700 |
| `bridge batches ls` 与全量清理 | 先列出 `1 files 322916 bytes`，全量清理后目录清空 |
| MCP `batch` | 26 个工具里含 `batch` / `batch_cleanup`；`batch` 成员用 `tab_id`（MCP 侧 snake_case） |
| MCP `batch_cleanup` | 先列出后按 `all: true` 清掉 1 个文件 / 322916 bytes，只动 `data/batches/` |
| 四条拒绝规则 | 超 20 条、批内 `tab:new`、批内 `tab:close`、嵌套批次——整批被拒且不下发 |
| trace | 批次展开成 N 对，键 `<batchId>#<位置>`；`out=timeout/skipped/soft` 分得开 |
| learner | `timeout` 与 `not_started` **没有**被记成失败教训，卡片里只有真实的 `command_failed` 与 `oversized_result` |
| 真机上唯一一次「批内成员超时」 | 批里的 `screenshot` 成员报 `batch timeout`——`chrome.tabs.captureVisibleTab` 自己没有超时，窗口在后台不绘制时它会一直挂着，直到批次预算到期。批次超时机制兜住了它（整批没有卡死），但截图值得有自己的预算 |
| 截图的「标签名」可能对不上图像 | `captureVisibleTab` 拍的是窗口里**当前可见**的标签；策略只在没有授权时要求「目标标签可见」，有授权时 `findGrant` 不再检查这一条。真机上点名 Klaviyo 的那一批，存下的 PNG 与 QQ 邮箱那张字节完全相同。批里有截图时应先 `tab:switch` 到目标标签 |

### 10.3 性能测量

基准工具落在 `scripts/bench-batch.ts`（`bun run bench:batch`）：一条长连接上，
把同一组只读命令分别按「逐条发 N 个信封」和「一个批次发 1 个信封」两种方式跑，
各自取中位数，报往返次数、桥侧墙钟和每条命令的耗时。

实测数据与读法见 [`batch-commands.md` 的「性能评测」一节](./batch-commands.md#性能评测)
——**那份是权威副本**，本节只保留方法，不复制表格，免得两处各改一半。

控制面自己那一半另有 Go 基准（`apps/bridge-core/internal/core/batch_bench_test.go`，
`bun run bench:go`）：它量的是同一个 N 条命令走**一个信封**与走 **N 个信封**的差别，
不需要浏览器，因此同一份代码跑出来的数字是可比的——只是单次运行的抖动在 2%–13%，
要抓回归得固定 `-benchtime` 和 `-count`，再用 `benchstat` 比（CI 目前不跑这组基准，见
[`batch-commands.md` 的「专门的基准测试」](./batch-commands.md#专门的基准测试)）。它给出的
结论与端到端脚本不冲突但也不相同——**批次在控制面上更贵**（20 条，5 次运行的中位数：
85.0 µs 对 71.2 µs）。

原因在**结果数据的待遇**上：单命令的响应在交付路径上是原样透传的（它只被读一次，
读是为了记 trace；不重新编码），而批次的成员结果必须解成结构体再编码回去。
`BenchmarkBatchResponseJSON` 同口径量了响应侧的两条路——20 条成员，逐条 16.2 µs 对批次
29.2 µs，差 13.0 µs；这 29.2 µs 里 JSON 占 26.0 µs（解码 16.7 + 重编码 9.3），而
`FinalizeBatch` 的「数五个桶」只要 0.67 µs——钱花在搬数据，不在计数。而往返总差是
13.8 µs，与响应侧这一段几乎相等：批次更贵几乎全部出在这里。省下来的是 agent 那一侧的
推理时间。两层分开量，才不会把微秒说成秒。

**怎么读这张表**（这是它唯一诚实的读法）：

- **桥侧省的是毫秒，而且不成比例**：20 条命令省 18.6ms，1.34 倍。桥本来就不是
  瓶颈——**估算**（不是本机实测）：10 步任务里桥总共约 200ms，而 LLM 推理是
  10–30s。倍数的抖动（N=6 只有 1.07x、N=8 却是 1.37x）说明这部分差异被单次
  测量的噪声主导，不要当成稳定倍数。
- **真正的收益是往返次数**：N 条命令从 N 次往返变成 1 次，中间少掉 N−1 次
  LLM 推理。**按每次推理 1–3s 估**（这是估算，取决于你的模型和提示长度，
  本机没有测），N=16 时省的是 **15–45 秒**——比桥侧那 12.8ms 大三个数量级。
  这才是这个特性的卖点。
- 所以这个特性的卖点是「agent 少想 15 次」，不是「桥变快了」。

### 10.4 人工验证清单

自动测试与真机记录之外，想自己确认一遍时用这份。每一项都给了**通过标准**——
没有通过标准的检查只是一次参观。

```bash
bridge browser:list                              # 先确认有浏览器在线
bridge --browser <id> --timeout 30000 batch '[…]' # 四条只读命令
```

| 检查 | 做法 | 通过标准 |
|---|---|---|
| 顺序执行 | 一批里放 4 条只读命令 | 四段输出都在、顺序与给的一致 |
| 计数互斥 | 看最后一行汇总 | `ok/failed/timed out/not started/stored` 五个桶加起来 = 条数 |
| 预算兜底 | 给一条慢命令一个小预算 | 第一条报 `batch timeout`，后面的报 `not started` |
| 预算夹紧 | 成员声明 `timeout: 10000`，批次预算 1 秒 | 成员自己失败（`Element not found within 498ms`），不是拖垮整批 |
| 超限落盘 | 对大页面跑 `gethtml` | `too large, saved to a file` + 路径，`stored` 不是错误 |
| 结果文件 | `bridge batches ls` 与清理命令 | 只列 `data/batches/` 下的文件，清完目录空 |
| 超时两档 | 让只读命令超时、再让 `click` 超时 | 前者说「可以安全重试」，后者说「可能已经生效，先确认页面状态」 |
| 不学假教训 | `bridge memory show <host>` | 卡片 failures 里只有真失败，没有 `batch_timeout` / `not_started` |
| MCP 一致 | `tools/list` + 一次 `tools/call` | 有 `batch` 与 `batch_cleanup`；回 N 个结果，格式与 CLI 一致 |

**症状对照表：**

| 症状 | 含义 |
|---|---|
| `No tab with id: 0.` | 扩展还是旧代码，Chrome 没 Reload |
| 顺序与给的不一致 | 执行模型被改坏了 |
| 汇总的桶加起来 ≠ 条数 | 计数互斥性被破坏了（`stored` 不重复计入 `ok`） |
| 超时之后其余成员还是跑了 | 预算没有真正约束批次 |
| 有副作用的命令超时却给了「可以安全重试」 | 两档文案没有分开 |
| 超时的成员被夹成 0ms | 0 在下游读作「没声明 timeout」，命令会回退默认超时继续跑 |
| 大结果直接报错了 | 「超限落盘」这条路没走通 |
| `batches ls` 列出了别的东西 | 清理路径越界了 |

### 10.5 端到端（后续）

- **15 步真实任务的前后对比**：同一个任务跑逐条版与批次版，对比往返次数、
  桥侧耗时、agent 轮次。

---

## 11. 已决议 / 仍待定

### 已决议（2026-12-11 评审）

| # | 问题 | 决议 |
|---|---|---|
| 1 | 批内并发 | **不做**。并发归调用端，批次只负责减少往返（§3.3） |
| 2 | 批次总预算默认值 | **30s**。理由：打开页面慢，之后的操作快（§5.2） |
| 3 | MCP 客户端能否并发调用 | **暂时不管**——并发不归批次管，这个问题的答案不影响设计 |
| 4 | `batch` 工具要不要给 CLI | **要**。`bridge batch` 与 MCP 同源（§9） |
| 5 | 批内 Takeover 窗口 | **不分段**。SW 持有顺序循环，Takeover 在每条命令的执行点上复核——不用把批次切段来换取复核粒度（§7.2） |
| 6 | learner 对超时的处理 | `batch_timeout` 必须排除在失败桶外（§8.3）——是改动项不是选择题 |
| 7 | 一个批次的条数上限 | **20 条**（§4.4） |
| 8 | 超时的命令事后能拿到结果吗 | **不能**（除非做 job 轮询）。标记为 `batch_timeout` 失败，agent 自己重试（§6.2） |
| 9 | "unknown" 的命名 | 改叫 **`batch_timeout`**，作为 `error` 的专门错误码，不再是独立状态（§6.1） |
| 10 | 批次里允许 `tab:new` / `tab:close` 吗 | **都不允许**，入口硬校验（§3.4） |
| 11 | CLI 的 `bridge batch` 传参形式 | **JSON**（§9） |
| 12 | 批次结果要不要分页 | **不分页**。超出的落盘 + 给指针，不做内存分页（§4.5.4） |
| 13 | 批次结果的呈现格式 | **分段文本 + 小标题**（每条一个 JSON 块 + 末尾汇总行）（§4.5.1） |
| 14 | 结果太大怎么办 | **不报错**：落盘 + 给指针，并提示用更窄的 selector 重读（§4.5.2） |
| 15 | `batch_timeout` 的文案怎么写 | **分两档**：只读/幂等 → `batch timed out; this command did not complete and can be retried`；有副作用 → `batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying.`（§6.2） |
| 16 | 批次结果文件谁来清理 | **不自动清理**。提供 `bridge batches ls/rm`（CLI）和 `batch_cleanup`（MCP），删不删、删多少由用户自己决定（§4.5.2） |

### 仍待定

**无。** 2026-12-11 评审的 16 项全部落定，可以写 ADR 了。

---

## 12. 明确不做的事

以下都**看起来**像性能优化，实际收益在噪声级别（µs 级 vs 一次 SW 唤醒的 50ms）：

- Go 侧 JSON 编解码：路由器每条命令解 3 次 JSON（`router.go:208/218/299`），
  改成解一次是 1.05x
- trace 落盘：每条命令 2 次 append，几十 µs
- 路由器加无锁队列 / 换更快的 JSON 库：同上

**把它们列进"100 倍方案"是自欺欺人。** 真要省，就一起省，但别当成收益来汇报。

另外明确不做的：

- **批次结果文件的自动淘汰**（保留最近 N 个、自动按时间删）——删不删、删多少
  由用户用 `bridge batches rm` 自己决定（§4.5.2）
- **批内并发**（§3.3）、**内存分页**（§4.5.4）、**job handle + 轮询**（§6.3）、
  **"处理中"状态**（§6.3）——各自的理由见对应小节

另外：**"100 倍"在端到端任务墙钟上做不到**（桥只占 ~1%，LLM 推理是大头）。
能称为 100 倍的只有一件事——**可重复任务的 agent 轮次**，
也就是"批量 + 定点读 + routine 回放"三件套。本设计只做第一件。

---

## 附录 A：实测方法

```bash
# CLI 路径（进程 spawn + WS 往返）
for i in $(seq 20); do
  /usr/bin/time -p bridge --browser b-6e3ea4a5 tab:list >/dev/null
done

# MCP 路径（无进程 spawn）
# POST /mcp → initialize → notifications/initialized → tools/call
```

SW 冷启动的影响：连打 30 条（热），睡 40s，再打 1 条（冷），对比。
