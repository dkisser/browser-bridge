# ADR-0064 落地验证记录

对应 [ADR-0064](../../adr/0064-snapshot-observes-and-memory-is-pulled.md)：快照只观察，记忆靠拉取，机器学到的内容只剩一种——按页面视图（Page View）划分的读取策略。

本目录保留这次改动前后的门禁与测试原始输出。命令在 macOS（Darwin arm64）上执行，Go 1.27.2、Bun 1.3.14、Node 24。

## 门禁

| 文件 | 内容 | 结果 |
| --- | --- | --- |
| [00-baseline-check.log](00-baseline-check.log) | 改动**前**的 `bun run check` | EXIT=0；397 个 Bun 测试、8 个 Go 包 |
| [01-check.log](01-check.log) | 改动**后**的 `bun run check` | EXIT=0；lint 0 issues、199/199 个文件带版权头、398 个 Bun 测试、8 个 Go 包 |

门禁是 `bun run check`：biome + gofmt + `go vet` + golangci-lint，然后版权头、`tsc --noEmit`，最后 `bun test` 与 `go test -race -count=1 -tags bench ./...`。BATS 安装测试不在门禁内，本次也没有触及安装路径。

## 分项证据

| 文件 | 命令 | 结果 |
| --- | --- | --- |
| [02-go-test.log](02-go-test.log) | `go -C apps/bridge-core test -race -count=1 -tags bench ./...` | 8 个包全部 ok，EXIT=0 |
| [03-bun-test.log](03-bun-test.log) | `bun test` | 398 pass / 0 fail，EXIT=0 |
| [04-extension-test.log](04-extension-test.log) | `bun test apps/extension/tests/` | 263 pass / 0 fail，EXIT=0 |
| [05-tools-list-golden.log](05-tools-list-golden.log) | `go -C apps/bridge-core test -run TestToolsListMatchesTheContract -v ./internal/http/` | 28 个工具的 golden 契约一致，EXIT=0 |
| [06-verify-memory.log](06-verify-memory.log) | `node scripts/verify-memory.mjs` | 11 条 PASS，EXIT=0 |

## 这条链路被逐条断言了什么

[06-verify-memory.log](06-verify-memory.log) 是端到端走一遍拉取模型，11 条断言各钉一件事：

| 断言 | 证明了 |
| --- | --- |
| snapshot: observation only, no site knowledge, no auto filter | 快照只返回观察，没有站点知识，也没有 `auto` 过滤器 |
| scoped read -> operation id -> explicit success -> candidate | 一次带结构化选择器的读取给出 operation id，显式 success 反馈把它变成 candidate |
| pull: one page view, conditions unverified, no recall id on the CLI | CLI 的拉取是纯存储读：只给一个页面视图，条件标为未验证，CLI 侧不签发 recall id |
| pull without a url: every strategy, matched to no page | 不带 url 的拉取返回该 host 的全部策略，并标为「不匹配任何页面」 |
| service pull: a recall id for the page view, conditions unverified | 经守护进程的拉取签发 recall id，条件同样未验证 |
| recall execution: scoped read, host/path/landmark recheck attached | 按 recall id 执行时，读取仍带结构化选择器，并附带 host/path/landmarks 三个复核条件 |
| adoption: an explicit success over a recall verifies it | 对召回读取显式报 success 会把它确认为 verified |
| mismatch: the read is refused and stays scoped to its selector | 条件不符时读取被拒绝，且不会放大成整页 |
| landing: one pointer line, never the knowledge itself | 落地只给一行指针，绝不带知识本身 |
| store: no page text, no row id, no subject on disk | 磁盘上没有页面正文、行号或标题 |
| list and rm: the host is listed, then forgotten | 列出与删除照旧可用 |

同一条链路还在 `apps/bridge-core/e2e/knowledge_test.go` 里用真实的 MCP 与路由传输走了一遍（见 [02-go-test.log](02-go-test.log) 的 `browser-bridge/e2e`），扩展是唯一被替身的那一环；控制面那半边的执行前复核也在那里断言：落在召回范围之外的读不计入采用，回报 success 会被 `read_not_learnable / recall_scope_mismatch` 拒绝。

## 契约变化

| 表面 | 之前 | 之后 |
| --- | --- | --- |
| `snapshot` 的 filter | `auto` / `interactive` / `full`，默认 `auto` | 只有 `interactive` / `full`，默认 `interactive` |
| `snapshot` 的内容 | 树 + 站点卡片（site map / 失败经验 / 操作序列 / 推荐） | 只有观察：树、refs、document id、标题、URL |
| 落地结果 | 注入卡片 | 固定形状的记忆指针：host + 策略数 + 如何拉取，绝不带策略本身 |
| `memory_show` | 按 host 取整张卡片 | 按 host + url 取策略（Page View = host + path，去 query 与 fragment） |
| `memory_search` | 按 `tab_id` | 按 host + url，与 `memory_show` 同键 |
| 读取入口 | 先快照观察，再按 Recall ID | 可直接按 Recall ID 或按存储的结构化选择器执行 |
| 学习 | 被动学习器 + 显式反馈 | 只有显式反馈；没有 landmarks 的读不可学习 |
| 存储内容 | map / failures / procedures / strategies | 只有 strategies |
| 压缩器 | `BRIDGE_MEMORY_API_KEY` 可选压缩 | 随 ADR-0022 一起退场 |

## 已知代价

- ID 形状的路径段不折叠：`/orders/12345` 与 `/orders/12346` 是两个视图，各学各的。这是 ADR-0064 明示的取舍，等真实站点给出规则再改。
- CLI 的 `bridge memory show` 与守护进程里的拉取不是同一进程：只有进程内签发的 recall id 可用，所以 CLI 侧给的是存储的结构化选择器。
- 拉取是纯存储读，条件一律标为未验证——ADR-0026 的离线标注，现在标的是策略而不是 ref。
- 旧的 fixture 基线（6.75 → 4.75 次调用）测的是 map 与 failure 两层，随它们一起作废。

## 复现

在仓库根目录：

```sh
bun run check
node scripts/verify-memory.mjs
go -C apps/bridge-core test -race -count=1 -tags bench ./...
```
