# Memory 首版实施计划（已作废）

> **本计划已作废。** [ADR-0064](adr/0064-snapshot-observes-and-memory-is-pulled.md) 取代了它：快照只负责观察，记忆只按需拉取，机器学到的东西只剩「按页面视图划分的读取策略」一种。本页保留下来只为不让指向它的链接失效。

## 为什么作废

计划里的每一步都围绕当时的设计展开——把可复用知识增量写进 Site Card、让 Snapshot 自动推荐、在卡片里维护 Map / Failures / Procedures 三个分层——而 ADR-0064 把这些前提全部换掉了：

- **快照不再携带站点知识。** `snapshot` 只返回观察结果（伪树或其上下文字段、引用、文档 ID、标题、URL、截断统计），`auto` 过滤器被移除，默认回到 `interactive`，只有 `interactive` 与 `full` 两个取值。学习相关的管道仍然随结果返回：`operation_id`、`learning_eligibility`、`learning_reason`、`learningOpportunity`。
- **进入读操作不再以快照为先。** 已验证的策略可以直接执行——按 Recall ID，或按策略存下来的结构化选择器——不必先观察页面。执行时的复核依旧生效：host、path 与 landmark 掩码必须同时匹配，否则拒绝这次读取，且绝不把它扩大成整页读取。
- **记忆只按拉取交付。** `memory_show(host, url?)` 与 `memory_search(host, url?, query?)`（MCP）、`bridge memory show <host> [url]` 与 `bridge memory search <host> [url] [query]`（CLI）读的是存储，不碰浏览器，因此没有 `tab_id`，也没有 `timeout_ms`。落地结果只携带一条固定形状的记忆指针，绝不携带知识本身。
- **学习只有一条路径。** 一次操作签发 `operation_id`；显式的 `memory_feedback` 带上用途创建候选；通过 Recall ID 显式采用并给出语义上的 `success` 才把它转为已验证；`invalid` 让它转为可疑，两次连续失败则淘汰。
- **Map / Failures / Procedures 三层不再被学习或写入。** 旧卡片仍能解析，它们的旧条目读作空，并在该卡片下一次被写入时消失；没有迁移会删除用户数据。站点地图不再离线解析，因此 `bridge memory show --resolve` 与 `mode: context` 的快照回复都已移除。
- **被动学习器停止。** 没有后台学习器，也没有 `bridge memory learn`。`bridge memory list` / `show` / `history` / `rm` / `bench` 保留；`search` 与 `feedback` 需要运行中的服务。

## 现在该看哪里

- 决策：[ADR-0064](adr/0064-snapshot-observes-and-memory-is-pulled.md)，以及完整的 [ADR 索引](adr/README.md)。
- Agent 侧怎么用：[skills/browser-bridge](../skills/browser-bridge/SKILL.md) 与 [skills/browser-bridge-memory](../skills/browser-bridge-memory/SKILL.md)。
- 手工验收：[verifying-self-learning.md](verifying-self-learning.md)。
- 改造评估：[memory-reuse-assessment.md](memory-reuse-assessment.md)。
