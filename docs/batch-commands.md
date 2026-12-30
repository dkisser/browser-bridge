# 批量命令（batch）

每个 DOM 操作和所有 Ref 访问都要在该成员的 `params.documentId` 中传入原快照的 ID。比如 `{"command":"click","tabId":12345,"params":{"selector":"@e2","documentId":"<原快照 ID>"}}`。导航后先获取新快照，下一批再执行操作。无 Ref 的观察允许省略 ID 或传 `null`。

一条命令一次往返。`batch` 把 N 条互不依赖的命令装进**一个信封**发出去，浏览器扩展
按顺序执行完，一次回来 N 个结果，整批共享**一个预算**（默认 30 秒）。

```bash
bridge --browser b-6e3ea4a5 --timeout 30000 batch '[
  {"command":"navigate","tabId":12345,"params":{"url":"https://github.com"}},
  {"command":"snapshot","tabId":12345,"params":{"filter":"interactive"}},
  {"command":"gettext","tabId":12345,"params":{"selector":"h1"}}]'
```

示意输出（内容取决于页面）：

```
[1] navigate (tab 12345) -> ok
  {
    "url": "https://github.com",
    "title": "GitHub"
  }
[2] snapshot (tab 12345) -> ok
  {
    "snapshot": "Page: GitHub | https://github.com\nlink [Explore] href=\"/explore\" @e3",
    "truncated": false,
    "nodes_total": 312,
    "nodes_emitted": 1,
    "tier": 0
  }
[3] gettext (tab 12345) -> ok
  {
    "text": "Explore the world's leading AI developer platform."
  }

Batch summary: 3 ok | 0 failed | 0 timed out | 0 not started | 0 stored
```

---

## 它解决的是「往返次数」，不是「毫秒」

agent 每发一条命令，就要等一次结果、再想一次下一步。一个 15 步的任务就是 15 次
往返、15 次模型推理。`batch` 把其中互不依赖的那几步合并成**一次**往返：

```
逐条：  命令 → 结果 → 想 → 命令 → 结果 → 想 → …   （15 次往返，15 次推理）
批次：  [命令 × 15] → 15 个结果 → 想                （1 次往返，1 次推理）
```

**桥本身不是瓶颈。** 一次命令在桥这一侧只花几毫秒（见下面的实测），而一次模型
推理通常要 1–3 秒（**这是估算**，取决于模型、提示长度和并发，本机没测）。
所以这个特性省下的不是毫秒，是**中间那 14 次推理**——按每次 1–3 秒估，是
十几秒到四十几秒。

> 那些毫秒数字也有，但它们小到撑不起任何宣传。下面的[性能评测](#性能评测)一节
> 同时给出两类数字，并且明确标出哪些是实测、哪些是估算。

---

## 怎么用

### 命令行

```bash
# 一个 JSON 数组，每个成员形如 {"command": "...", "tabId": 123, "params": {...}}
bridge --browser <browser-id> --timeout 30000 batch '[{"command":"pageinfo","tabId":12345}]'

# 批次结果文件（太大回不来的结果会落盘）
bridge batches ls              # 列出：批次 id、文件数、字节数、时间
bridge batches rm <batchId>    # 清掉一个批次
bridge batches rm --all        # 清掉全部
```

`--timeout` 在这里是**整批的预算**（默认 30 秒），不是每条命令的。

### MCP

MCP 侧多两个工具，`batch` 与 `batch_cleanup`：

```jsonc
{
  "name": "batch",
  "arguments": {
    "commands": [
      { "command": "pageinfo", "tab_id": 12345 },
      { "command": "gettext", "tab_id": 12345, "params": { "selector": "h1" } }
    ],
    "timeout_ms": 30000
  }
}
```

`commands` 必填，最多 20 条；成员的目标标签用 `tab_id`（MCP 侧是 snake_case）。
`timeout_ms` 是整批预算，最小 100、默认 30000。

`batch_cleanup` 入参 `{batch_id?, all?}`，用来列出/清理批次结果文件。

工具总数因此从 24 变成 26。

### 规则

| 规则 | 原因 |
|---|---|
| 最多 20 条命令 | 一批太多会让单条命令分不到预算，失败也没有信息量 |
| 整批一个预算，默认 30 秒 | 打开页面慢、之后都快；预算是**整批**的，不是每条的 |
| 不允许 `tab:new` | 新标签页的 id 是执行完才知道的，后面的命令引用不了它 |
| 不允许 `tab:close` | Chrome 会复用标签页 id，关掉再开可能拿到同一个 id，后面的命令会打到别的页面 |
| 不允许嵌套批次 | 批次是一种执行模型，不嵌套 |
| 不做并发 | 并发是调用端的能力；批次只负责减少往返 |
| 结果不分页 | 超出的落盘并给指针，不在内存里攒着等翻页 |

### 四个结果状态

批次对每条命令都如实回答「到底发生了什么」，包括**没拿到结果**的情况：

| 状态 | 含义 | agent 该怎么做 |
|---|---|---|
| `ok` | 成功 | 用结果 |
| `error` | 失败，`errCode` 说明原因 | 看 `errCode` 和文案再决定 |
| `not_started` | **没派发出去**（预算在轮到它之前就耗尽了） | 可以安全重试 |
| `stored` | 成功，但结果太大回不来，已落盘 | 用给的路径或指针重读 |

超时时**不给命令一个新状态**，而是 `error` + 一个专门的错误码 `batch_timeout`，
并且文案分两档——因为重试的安全性不一样：

| 档 | 适用命令 | 文案 |
|---|---|---|
| 安全 | 只读/幂等的命令 | `batch timed out; this command did not complete and can be retried` |
| 有副作用 | `click`、`type` | `batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying.` |

### 结果文件

单个结果超过 10 万字符时**不报错**，而是落盘并把指针给你：

```
[1] gethtml (tab 12345) -> too large, saved to a file
  Result is 317K, past the 100K limit for one response.
  Full content: ~/.browser-bridge/data/batches/<batchId>-0.json
  You can also re-read this one with a narrower selector.
```

结果文件**不会自动清理**——留着，直到有人用 `bridge batches rm` 或
`batch_cleanup` 叫它走。它们只待在 `data/batches/` 里。

### 两个实际使用中的注意点

- **扩展刚更新过，需要先 Reload。** Chrome 不会自动重读解压扩展的磁盘文件，
  必须去 `chrome://extensions` → Browser Bridge → Reload 点一次。症状是
  `No tab with id: 0.`——旧扩展不认识 `batch`。
- **截图会先切到你点名的那一页。** `screenshot` 会先把目标标签页选中再抓图，
  并且不还原——拍的就是你命名的那个标签（ADR-0071）。只有目标是 Agent 标签
  （`tab:new` 开的）且该 origin 有 Read grant 时才静默执行；人类标签每次都会
  询问，被拒绝的 origin 直接硬拒绝。批里有截图时请知道这会把用户的视线切过去。

---

## 性能评测

### 评测工具

`scripts/bench-batch.ts`（`bun run bench:batch`）。它在**一条长连接**上，把同一组
只读命令分别按两种方式跑：

- **逐条**：N 个信封，一个一个发，一个一个等；
- **批次**：一个信封装同样的 N 条命令。

两种方式各跑多轮取中位数，报往返次数、桥侧墙钟和每条命令的耗时。用一条连接是
因为 agent 就是这么连的（一个 MCP 会话、顺序调用）；每次命令重连的话，量到的就
是握手而不是批次。

```bash
bun run bench:batch --browser <id> --tab <tab>                # 默认 4 条、5 轮
bun run bench:batch --browser <id> --tab <tab> --count 16      # 16 条
bun run bench:batch --browser <id> --tab <tab> --count 16 --json
```

### 实测结果

本机实测（MacBook Pro `MacBookPro17,1`、Chrome 158、本地 daemon、QQ 邮箱页，
4 类只读命令轮转，5 轮取中位数）：

| N | 逐条桥侧 | 批次桥侧 | 省下 | 倍数 |
|---|---|---|---|---|
| 2 | 6.3 ms | 6.0 ms | 0.4 ms | 1.06x |
| 4 | 14.7 ms | 12.6 ms | 2.1 ms | 1.17x |
| 6 | 15.8 ms | 14.7 ms | 1.1 ms | 1.07x |
| 8 | 35.6 ms | 26.0 ms | 9.7 ms | 1.37x |
| 12 | 41.0 ms | 33.0 ms | 8.0 ms | 1.24x |
| 16 | 57.9 ms | 45.1 ms | 12.8 ms | 1.28x |
| 20 | 73.6 ms | 55.0 ms | 18.6 ms | 1.34x |

### 怎么读这张表

**桥侧：省的是毫秒，而且倍数不稳。** N=6 只有 1.07x、N=8 却有 1.37x——这部分
差异被单次测量的噪声主导，不要当成稳定倍数。桥本来就不是瓶颈。

**Agent 侧：真正的收益是往返次数。** N 条命令从 N 次往返变成 1 次，中间少掉
N−1 次模型推理。

> **估算，不是实测：** 按每次推理 1–3s 估（取决于你的模型、提示长度和并发），
> N=16 时省下的是 **15–45 秒**——比桥侧那 12.8ms 大三个数量级。同理，「10 步
> 任务里桥总共约 200ms、模型推理 10–30s」也是估算，本机没有测。

**所以结论是：** 这个特性的卖点是「**agent 少想 15 次**」，不是「桥变快了」。
把它宣传成「延迟降低 N 倍」是错的——桥侧那点毫秒撑不起这句话。

### 换成你自己的任务测

1. 挑一个**只读**的页面（`pageinfo` / `gettext` / `gethtml` / `snapshot` 四类
   轮转就是工具的默认场景）。
2. `--count` 从 4 往上加到 20（上限），看倍数的走势。
3. `--repeat` 至少 5 轮取中位数——轮数太少会被单次抖动骗。
4. 想用自己任务里的真实命令，就把它们替换进脚本里的 `scenario()`。

**正常的样子：** 桥侧时间随 N 大致线性增长（不会爆炸），往返次数严格是 N → 1。
**不正常的样子：** 批次比逐条还慢，或者批次里有 `error`——后者说明某条命令本身
失败了，量到的是失败路径，不是批次的开销。

---

## 专门的基准测试

上面那个脚本量的是**整条链路**——要一个真浏览器、真扩展、真 daemon。仓库里另有
一组 Go 基准，量的是**控制面自己**的那一半：不需要浏览器、不需要网络，同一份代码每次
跑出来的数字都可比。

这组基准**目前不在 CI 里跑**（`base-check.yml` 只跑 `bun run check`，里面没有 `-bench`），
所以控制面性能回归不会让 CI 变红。它们是给你手动对比用的：改完控制面跑一遍，和上一次的
数字比。

```bash
cd apps/bridge-core && go test -run '^$' -bench . -benchmem ./internal/core/
bun run bench:go                     # 仓库根目录，等价
```

| 基准 | 量什么 |
|---|---|
| `BenchmarkControlPlaneRoundTrip` | 同一批 N 条命令走完整控制面路径：校验、记 trace、编码、下发，再把扩展的回答变回 N 条结果。分 `batch/N`（一个信封）与 `single/N`（N 个信封）两支 |
| `BenchmarkBatchRejection` | 被拒的批次（超上限 / 禁命令 / 嵌套批次）在被记录和下发之前的检查成本 |
| `BenchmarkFinalizeBatch` | 响应侧：数五个桶、把超限结果换成文件指针 |
| `BenchmarkBatchResponseJSON` | 批次响应侧那段 JSON：把 N 条成员解出来、再编码回去 |
| `BenchmarkBatchStoredResult` | 超大结果落盘那条路（磁盘密集） |
| `BenchmarkFormatBatchResults` | agent 真正读到的那段文本 |

### 实测结果

本机（Apple M1，Go 1.27.1，`-benchtime 3s`）。往返表是 **5 次运行的中位数**
（`-count 5`）——单次运行的抖动能到 13%，取中位数才看得出趋势：

| N | batch（1 次往返） | single（N 次往返） | 差 |
|---|---|---|---|
| 1 | 9.8 µs | 3.5 µs | +6.3 µs |
| 4 | 21.8 µs | 13.6 µs | +8.3 µs |
| 8 | 38.9 µs | 28.4 µs | +10.5 µs |
| 16 | 68.0 µs | 56.3 µs | +11.7 µs |
| 20 | 85.0 µs | 71.2 µs | +13.8 µs |

**这里有个反直觉的结果：批次在控制面上比 N 条单命令更贵**，每多一条成员大约多
花 0.4 µs。

原因不在「批次的信封更大」，而在**结果数据的待遇不同**：逐条发的时候，每条命令的
结果**原样透传**（不重新编码）；发一个批次的时候，N 条成员结果必须先被**读成结构化
数据**，再**编码**回去。

`BenchmarkBatchResponseJSON` 把这笔钱量出来了——两条路同口径，都算上封装信封那一圈
（同样是 5 次运行的中位数）：

| 响应侧的 JSON，20 条成员 | 逐条 | 批次 | 差 |
|---|---|---|---|
| 合计 | 16.2 µs | 29.2 µs | **+13.0 µs** |
| 其中：把成员解出来 | — | 16.7 µs | — |
| 其中：重新编码回去 | — | 9.3 µs | — |

**钱花在 JSON 上，不在计数上。** 批次那 29.2 µs 里，光 JSON 就占 26.0 µs；而
「数五个桶」（`FinalizeBatch` 的纯计算）另算，只要 **0.67 µs**——两者差了近 39 倍。
把成员当结构化数据来回搬，才是批次在控制面上更贵的原因。

而往返总差（20 条，13.8 µs）和响应侧这一段的差（13.0 µs）在噪声范围内相等：**批次
在控制面上更贵，几乎全部是因为响应侧要把成员解出来再编码回去**。

这两个数用的都是**极小的结果**（每个成员 16 字节），所以 26.0 µs 是**下界**：真实载荷
越大，重新编码那半越贵。

**这不矛盾，也不影响结论。** 控制面多花的是十几微秒，批次省下的是 N−1 次模型
推理（秒级）。用十几微秒换十几秒，这笔账永远是赚的。

但它也说明了两件以前没写清的事：

- **一条命令的批次不划算**：`batch/1` 比 `single/1` 贵 2.8 倍。批次的意义要到
  N 大于 1 才出现。
- **别拿控制面的数字去宣传延迟**：在这一层批次是负优化，在 agent 那层才是正优化。

其余几项（单次运行——各项互不相关，量级够用，不必取中位数）：

| 基准 | 结果 | 说明 |
|---|---|---|
| `BenchmarkBatchRejection` | 79–151 ns/op，1 次分配 | 被拒的批次必须便宜——它在被记录和下发之前就返回 |
| `BenchmarkFinalizeBatch` | 109 ns（1 条）→ 666 ns（20 条），3 次分配 | 响应侧的纯计算，也就是「数五个桶」 |
| `BenchmarkBatchStoredResult` | 379 µs/op、312 KB/op | 写文件那条路是磁盘密集的，这就是「超限落盘」的价格 |
| `BenchmarkFormatBatchResults` | 747 ns（1 条）→ 11.4 µs（20 条） | agent 要读的那段文本 |

### 怎么用它们

改动控制面之后跑一遍，和改动前的数字对比。它量不到浏览器、量不到 agent——那部分
由上面的端到端脚本负责，两层分开看，才不会把微秒说成秒。

但**别拿一两次运行的差值当回归**：同一份代码连跑 5 次，数字本身就会在 **2%–13%** 之间
摆（上面那张表取的就是 5 次的中位数）。要抓回归就固定 `-benchtime` 和 `-count`，把前后
两次的输出用 `benchstat`（golang.org/x/perf）比，而不是肉眼比小数点。

---

## 怎么确认它真的在跑

```bash
bridge browser:list                              # 有浏览器在线
bridge --browser <id> --timeout 30000 batch '[…]' # 四条只读命令
```

**通过：** 四段输出都在、顺序与给的一致，最后一行是

```
Batch summary: 4 ok | 0 failed | 0 timed out | 0 not started | 0 stored
```

五个桶互斥、加起来等于命令条数。再顺手确认两件事：

- **预算兜住了整批**：给一个慢命令一个很小的预算，第一条应报 `batch timeout`，
  后面的应是 `not started`。
- **大结果落盘而不是报错**：对一个大页面跑 `gethtml`，应看到
  `too large, saved to a file` 加一个路径。

回归测试在代码里：

- `apps/bridge-core/internal/core/batch_test.go`——五个桶的计数、落盘、清理
- `apps/bridge-core/internal/core/router_batch_test.go`——上限、拒绝规则、trace 的形状
- `apps/bridge-core/e2e/batch_test.go`——MCP 与 CLI 两条入口的端到端
- `apps/extension/tests/batch-command.test.ts`——扩展侧的顺序执行、四个状态与超时

为什么是「一个往返」见 [ADR-0045](./adr/0045-a-batch-is-one-round-trip.md)。

---

## 相关文档

| 文档 | 内容 |
|---|---|
| [ADR-0045](./adr/0045-a-batch-is-one-round-trip.md) | 决策记录：为什么是「一个往返」而不是别的形状 |
| [`scripts/bench-batch.ts`](../scripts/bench-batch.ts) | 端到端性能评测工具本体 |
| [`batch_bench_test.go`](../apps/bridge-core/internal/core/batch_bench_test.go) | 控制面那一半的 Go 基准 |
| [`mcp-setup.md`](./mcp-setup.md) | MCP 接入方式与全部工具表 |
