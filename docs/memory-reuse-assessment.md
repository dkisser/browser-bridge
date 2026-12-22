# Memory 改造评估

[首版测试实证与复现步骤](evidence/memory/README.md)

**[已决定保留现有 Memory，在 Site Card 中增量加入可验证的只读策略](adr/0057-extend-site-cards-incrementally.md)。** 但 [ADR-0064](adr/0064-snapshot-observes-and-memory-is-pulled.md) 后来收紧了它：旧卡片的 Map、Failures 和 Procedures 不再继续生效，也不再被学习或写入。缺少知识列表时按空列表读取。首轮用 Gmail 的局部 Snapshot 验证“发现 → 反馈 → 拉取 → 显式采用 → 确认有效”。首版验证结果见下方链接。

## 为什么保留现有系统

模拟邮件站点的四类任务各跑七轮，两组都完成 28 次任务。开启现有卡片后，平均调用从 6.75 次降至 4.75 次。这个基准证明旧机制对脚本化 Agent 有价值，无法证明真实模型会采用新策略。它度量的是已经移除的 Map 与 Failure 分层，所以作为数字已经作废（ADR-0064）；这里保留它，是因为它解释了当初为什么要做这次改造，而不是当作今天的能力声明。

真实 Gmail 的局部快照 `tr:has([data-thread-id])` 在样本中将第一行查询从全页的 45,940 字符缩至 640 字符。隔离重放七次成功的局部快照没有生成卡片。模拟三次完整探索后，只得到 `snapshot → snapshot → snapshot → gethtml → snapshot`。这些结果来自此前的收件箱样本，仅覆盖当时的页面状态。

## 复用清单

| 能力 | 现有基础 | 首版处理 |
| --- | --- | --- |
| 命令追踪 | [Router](../apps/bridge-core/internal/core/router.go) 已关联 CLI、MCP、批次成员的请求和响应 | 复用调用关联，新增服务端签发的操作凭据，允许 Agent 在没有学习提示时也能引用刚完成的读取 |
| 学习调度 | [Manager](../apps/bridge-core/internal/memory/manager.go) 管理单写者与异步追踪 | 不再有后台学习：策略靠一次显式的反馈上报产生。学习机会仍在返回结果时判定，避免 Agent 结束后才收到提示 |
| 卡片存储 | [Store](../apps/bridge-core/internal/memory/store.go) 按站点缓存、原子替换，已有版本历史与删除入口 | 在 [SiteCard](../apps/bridge-core/internal/memory/types.go) 增加可选的策略列表。每条策略独立编号和版本，旧卡片缺字段按空列表读取；策略按页面视图（host + path）归属，path 以摘要形式落盘 |
| Failure | 已移除 | 不再被学习或写入。旧卡片里的失败条目读作空，并随卡片下一次被写入而消失。失效走 `invalid` 反馈路径，不需要一份独立的证据 |
| Map | 已移除 | 站点地图不再被学习或写入，也不再离线解析——`bridge memory show --resolve` 与 `mode: context` 的快照回复都已去掉。快照只返回观察结果 |
| Procedure | 已移除 | 不再被学习或写入。历史序列不会被自动迁移成策略或 Routine |
| 两阶段召回 | 已移除 | 不再注入：落地只携带一条固定形状的记忆指针，策略由 Agent 主动拉取。拉取按页面视图筛选，并有自己的字符预算 |
| 对外接口 | [MCP](../apps/bridge-core/internal/http/tools.go) 与 [CLI](../apps/bridge-core/internal/cli/send.go) 都只拉取，不注入 | MCP 和 CLI 共享服务端策略解析、反馈与搜索。CLI 离线读取存储文件，`search` 与 `feedback` 需要运行中的服务。CLI 拿不到 Recall ID——那是运行中守护进程的租约——所以它打印存下来的结构化选择器 |
| 测量 | [Bench](../apps/bridge-core/internal/memory/bench/runner.go) 已支持交替对照和站点改版 | 沿用测试框架，增加显式采用、语义反馈、返回字符数和错误目标数，计入学习与推荐开销。原先统计卡片展示的那个计数器需要重新定义（ADR-0064） |

## Agent 如何反馈

按 [ADR-0059](adr/0059-operation-id-for-feedback.md)，首版的 `snapshot`、`gettext`、`gethtml` 返回短期有效的 `operationId`，包括有助于判断知识有效性的执行失败。即使没有收到学习提示，Agent 也能调用 `memory_feedback(operationId, outcome, purpose?)`。

- 首次探索成功时，Agent 可以补充用途，Bridge 从实际操作中提取候选策略。
- 复用时，Agent 在执行命令时指定 Recall ID。反馈只需操作 ID 和判断结果，Bridge 自行关联推荐的知识版本。

## 三处容易出错的边界

**脱敏轨迹不能直接回放。** [safeSelector](../apps/bridge-core/internal/memory/types.go) 会替换属性值和部分文本，safeURL 会丢弃查询串与片段。建议在原始命令进入 Bridge 时单独检查允许复用的结构性参数，仅短期保留通过检查的操作证据。拒绝持久化文本定位、Ref、文档身份、私有值及脱敏占位符。保留原 Trace 脱敏规则。限制反馈中的自由文本，避免正文、搜索词或网页指令进入长期推荐和可选压缩器。

**反馈不能只依赖异步日志。** Trace 队列满时会丢记录，空闲学习也会延迟。反馈通过现有 Manager 串行合并，和后台学习共享完整的读改写临界区。仅锁住 Store.Put 无法防止两次更新互相覆盖。成功落盘后再确认反馈，重复提交只计一次。缺少操作证据时不晋升，普通浏览仍可继续。

**拿到推荐和使用推荐分开记账。** card_shown 只有展示统计。建议在服务内短期保存 Recall ID 到策略版本、浏览器、标签页和适用范围的映射。在 CLI/MCP 共用的路由处解析为普通只读命令，关联执行结果，再接受语义反馈。不得仅凭缓存的 Host 放行。沿用扩展权限和 [文档校验](../apps/extension/src/content.ts)，已有原文档身份时随命令传入。单页应用切换视图时需复核适用条件，无法确认就只给建议。失效时禁止回退为全页读取。

## 最小实施顺序与验收

[首版实施计划](memory-implementation-plan.md)列出了每步的开发范围、合并条件和首个端到端用例。

1. **先写失败用例。** 用脱敏邮件夹具复现多次局部快照不产生可复用策略。旧卡片仍可解析、旧的失败提示与模拟基准作为回归对照。
2. **打通一次反馈。** 用操作凭据关联成功的局部 Snapshot 和 Agent 的用途说明，创建 Candidate。服务重启后仍可读。旧卡继续学习不丢新字段。服务重启或知识删除后，旧凭据失效。
3. **打通显式采用。** 后续访问返回可调用的建议。比较完整快照和局部快照的发件人、主题、时间与星标。只有有效 Recall ID 对应的执行和语义成功才能贡献验证，同一次召回重复反馈不重复计数。未引用的相似命令不计采用。
4. **验证错误路径。** 切换站点、收件箱切换会话、列表为空、选择器失效、改版后返回错误对象。区分不适用、无法判断和可信失效。验证暂停推荐、恢复及淘汰。确认新增推荐没有泄露夹具里的私有值。
5. **扩大首版覆盖。** 复用同一通路支持 gettext、gethtml、主动检索和 CLI/MCP 契约测试。动态 Ref 解析、写操作及 Routine 自动生成留待后续。

同一文档去重、跨视图检查和 CLI 默认展示已明确。设计依据见 [ADR-0051 至 0060](adr/README.md#document-identity-and-knowledge-reuse)；今天的形态——快照只观察、记忆只拉取、机器只学读取策略——见 [ADR-0064](adr/0064-snapshot-observes-and-memory-is-pulled.md)。
