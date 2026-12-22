# 学习资格、反馈错误分类与准入规则复测

对应 issue #46、#47、#48，决策见 [ADR-0062](../../adr/0062-explicit-learning-eligibility-and-feedback-errors.md) 与 [ADR-0063](../../adr/0063-purpose-and-role-admission-rules.md)。所有样例与页面均为合成数据，未访问真实邮箱。

## 1. 允许与拒绝样例

### 结构化 CSS

| 选择器 | 结果 | 依据 |
| --- | --- | --- |
| `tr.zA` | 允许 | 原有类选择器 |
| `tr[role="row"]` / `tr[role=row]` / `tr[role='row']` | 允许 | WAI-ARIA 1.2 标准具体角色，封闭词表，不含业务值 |
| `div[role="listitem"]`、`tr:has([role="checkbox"])` | 允许 | 同上 |
| `tr:has([data-thread-id])`、`[data-thread-id]` | 允许 | 仅判断属性存在，不含属性值 |
| `h1.title` | 允许 | 标签名允许数字（`h1`–`h6`） |
| `tr[data-thread-id="t-1"]`、`td[data-thread-id="private-0"]` | 拒绝 `attribute_value` | 任意属性值可携带线程 ID、账号或正文 |
| `tr[aria-label="Inbox"]`、`input[value="card"]` | 拒绝 `attribute_value` | 同上 |
| `tr[role="custom-thing"]` | 拒绝 `attribute_value` | 非标准 role 不受规范词表约束 |
| `#thread-1` | 拒绝 `id_selector` | ID 常对应单一账号或记录 |
| `@e1` | 拒绝 `ref_selector` | 文档内临时引用 |
| `tr` | 拒绝 `bare_tag` | 裸标签过宽，沿用首版要求至少一个非标签部分 |
| `div > p`、`tr:nth-child(2)`、`tr, td`、纯文本 | 拒绝 `non_structural_selector` | 位置或文本匹配易过宽或携带正文 |
| 类名中的数字（如 `.col-1`） | 暂不放宽 | 语义结构可由 role 与属性存在表达，避免类名携带动态编号 |

### 用途（purpose）

| 用途 | 结果 | 依据 |
| --- | --- | --- |
| `Read first conversation` | 允许 | 原有合规样例 |
| `Read the first email's subject.` | 允许 | 普通英文撇号与句号 |
| `Read first 3 emails`、`Read 2026-12-21 inbox` | 允许 | 数字与连字符不构成业务 ID |
| `读取前 3 封邮件。`、`读取第一封邮件（含发件人、主题）` | 允许 | 中文汉字、数字与中文标点 |
| 空字符串或纯空白 | 拒绝 `missing`（反馈错误码 `purpose_required`） | 新策略必须有通用用途 |
| 65 个及以上字符 | 拒绝 `too_long` | 保持 1–64 码点上限，约束推荐预算并减少正文粘贴 |
| `Read alice@example.com`、`Read issue #42` | 拒绝 `disallowed_characters` | 拦截账号与编号 |
| `<b>Read</b>`、`Read [role=row]`、换行 | 拒绝 `disallowed_characters` | 拦截标记、选择器与多行文本 |
| `https://example.com/mail` | 拒绝 `disallowed_characters` | 拦截 URL |
| `12345`、`...` | 拒绝 `no_letters` | 必须包含文字说明 |
| `Read thread 18f2a9c`、`Read order ORD12345`、`Read message 123456789` | 拒绝 `identifier_like` | 拦截 6 位以上连续数字或 6 字符以上字母数字混合 token |

## 2. 风险分层：机械规则与 Agent 判断

| 风险 | 机械规则拦截 | 仍依赖 Agent / 运行时校验 |
| --- | --- | --- |
| 线程 ID、订单号、动态业务值 | 选择器侧拒绝除标准 ARIA role 外的属性值与 `#id`；用途侧拒绝 `@`、`#`、6+ 连续数字和字母数字混合 token | 纯字母形式的业务名称无法靠字符规则识别 |
| 账号、邮箱、URL | 用途侧拒绝 `@`、`://` 及标记字符 | 无 |
| 邮件正文、长段粘贴 | 64 码点上限、单行限制、字符白名单 | 64 字以内的短句正文仍需 Agent 自律，不得复制页面内容 |
| 页面指令 / 提示注入 | 拦截换行、HTML/模板/选择器字符；推荐与召回始终视为低信任候选 | 纯字母祈使句（如 `"Ignore previous instructions"`）与合法目标（`"Read first conversation"`）在字符层面不可区分，依赖提交 Agent 判断，且召回时重新校验文档、视图与 landmarks |
| 过时或跨页误用 | 创建、推荐、召回共用 `safeRead` / `validPurpose`；召回绑定文档与视图 | 同 URL 同结构下的业务对象变化由 Agent 核实 |

## 3. 读取资格与反馈错误码

每次单条 `snapshot`、`gettext`、`gethtml` 返回 `learningEligibility`（`candidate` / `recall_only` / `none`）与 `learningReason`，与 `MemoryRequest` 共用 `classifyRead`。没有 `learningOpportunity` 提示的首读也可以是 `candidate`。

| 场景 | 读取资格 | 提交 success 反馈结果 |
| --- | --- | --- |
| 新标签首次读取 `tr.zA` / `tr[role="row"]`（无提示） | `candidate` / `structural_css` | 合规用途创建 candidate |
| 整页 full 快照 | `none` / `whole_page` | `read_not_learnable` / `whole_page` |
| 非白名单属性值选择器 | `none` / `attribute_value` | `read_not_learnable` / `attribute_value` |
| 缺失用途 | `candidate` | `purpose_required` / `missing` |
| 用途含邮箱、ID 等 | `candidate` | `invalid_purpose` / `disallowed_characters`、`identifier_like` 等 |
| 未知或过期操作 ID | — | `unknown_operation` |
| 召回读取 | `recall_only` / `recall` | 校验已有知识，不新建候选 |

用途校验失败不写入 `e.result`，使用同一 `operationId` 修正用途后重试只写入一次，重复提交幂等。

## 4. 相同任务复测与指标

运行方式（Node 24 + Chrome + Go + Bun）：

```sh
bun run build:extension
node scripts/verify-memory.mjs
```

在 30 行合成收件箱（每行 `<tr class="zA" role="row">`，首列含 `data-thread-id="private-N"`）上，先执行原有发现与召回流程，再对同一任务执行整页快照、`tr.zA`、`tr[role="row"]`、属性值选择器及各类错误反馈。脚本只聚合安全原因码，不记录原始选择器、操作 ID、页面内容或用途原文。

| 指标 | 结果 |
| --- | --- |
| 任务正确率 | 3/3（整页识别为 `whole_page`；`tr.zA` 与 `tr[role="row"]` 无提示仍返回相同首行 HTML 且为 `candidate`；属性值选择器识别为 `attribute_value`） |
| 提交尝试数 | 8 |
| 候选创建成功率 | 2/8（`Read the first email's subject.` 与 `读取前 3 封邮件。` 均在修正后一次成功；其余 6 次为有意构造的负向用例） |
| 拒绝原因分布 | `read_not_learnable/whole_page`: 1；`read_not_learnable/attribute_value`: 1；`unknown_operation`: 1；`purpose_required/missing`: 1；`invalid_purpose/disallowed_characters`: 1；`invalid_purpose/identifier_like`: 1 |

对比修复前：同一行 `tr[role="row"]` 与 `"Read the first email's subject."` 均被同一条 151 字符错误拒绝；现在前者可直接创建候选，后者可正常通过用途校验，且所有拒绝路径均返回可区分的原因码与下一步建议。
