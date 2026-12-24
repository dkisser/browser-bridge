# 学习资格、反馈错误分类与准入规则复测

对应 issue #46、#47、#48，决策见 [ADR-0062](../../adr/0062-explicit-learning-eligibility-and-feedback-errors.md)、[ADR-0063](../../adr/0063-purpose-and-role-admission-rules.md) 与 [ADR-0065](../../adr/0065-tighten-the-purpose-and-role-admission-rules.md)。所有样例与页面均为合成数据，未访问真实邮箱。

> 本文第 1 节按 ADR-0065 收敛过两次：准入规则被收紧（存在形式的选择器不再受理），写法差异（空白、大小写、`i` 标志）不再被误拒，用途切词改为只按空白切分并做 NFC 规范化，数字判定统一为「词内 ≥3 位数字即拦」（日期/版本/时刻除外），不再按脚本豁免。

## 1. 允许与拒绝样例

### 结构化 CSS

| 选择器 | 结果 | 依据 |
| --- | --- | --- |
| `tr.zA` | 允许 | 原有类选择器 |
| `tr[role="row"]` / `tr[role=row]` / `tr[role='row']` | 允许 | WAI-ARIA 1.2 标准具体角色，封闭词表，不含业务值 |
| `tr[role = "row"]`、`tr[ role="row"]`、`tr[ROLE="row"]` | 允许 | 浏览器能匹配的写法差异，不应误拒；属性名大小写不敏感（ADR-0065） |
| `tr[role="row" i]`、`tr[role="ROW" i]` | 允许 | CSS 大小写不敏感标志，带标志时值可大写（ADR-0065） |
| `tr[role="ROW"]`、`tr[role="Row"]` | 拒绝 `non_structural_selector` | role 的**值**大小写敏感（HTML 的大小写不敏感属性名单不含 role），大写值在真实页面上匹配不到任何东西 |
| `tr[role="row" i]` | 允许 | CSS 大小写不敏感标志，值本身合法（ADR-0065） |
| `tr[role="link"]`、`tr[role="strong"]` | 允许 | 1.2 具体角色集此前漏掉了这两个（ADR-0065） |
| `div[role="listitem"]`、`tr:has([role="checkbox"])` | 允许 | 同上 |
| `h1.title` | 允许 | 标签名允许数字（`h1`–`h6`） |
| `tr[data-thread-id="t-1"]`、`td[data-thread-id="private-0"]` | 拒绝 `attribute_value` | 任意属性值可携带线程 ID、账号或正文 |
| `tr[aria-label="Inbox"]`、`input[value="card"]` | 拒绝 `attribute_value` | 同上 |
| `tr[role="custom-thing"]` | 拒绝 `attribute_value` | 非标准 role 不受规范词表约束 |
| `[id]`、`[name]`、`[value]`、`[href]`、`[data-x]`、`tr:has([data-thread-id])` | 拒绝 `non_structural_selector` | 存在形式命中与 `#id` 相同的一批对象，且召回只取第一个匹配（ADR-0065） |
| `tr[role~="row"]`、`tr[role!="row"]`、`tr[role == "row"]` | 拒绝 `non_structural_selector` | 不是等值写法，属于形状问题而非取值问题 |
| `#thread-1` | 拒绝 `id_selector` | ID 常对应单一账号或记录 |
| `@e1` | 拒绝 `ref_selector` | 文档内临时引用；扩展对 ref 恒报 `matched=false`，故先判 ref 再判匹配 |
| `tr`、`div` | 拒绝 `bare_tag` | 裸标签过宽，沿用首版要求至少一个非标签部分 |
| `hello`、`secret message` | 拒绝 `non_structural_selector` | 不是元素名的裸词是文本选择器 |
| `div > p`、`tr:nth-child(2)`、`tr, td` | 拒绝 `non_structural_selector` | 位置匹配易过宽 |
| 类名中的数字（如 `.col-1`） | 暂不放宽 | 语义结构可由 role 表达，避免类名携带动态编号 |

### 用途（purpose）

| 用途 | 结果 | 依据 |
| --- | --- | --- |
| `Read first conversation` | 允许 | 原有合规样例 |
| `Read the first email's subject.` | 允许 | 普通英文撇号与句号 |
| `Read first 3 emails`、`Read 2026-12-21 inbox` | 允许 | 数字与连字符不构成业务 ID |
| `读取前 3 封邮件。`、`读取第一封邮件（含发件人、主题）` | 允许 | 中文汉字、数字与中文标点 |
| `打开Chrome浏览器第3个标签页`、`在PDF中查看第2页` | 允许 | 中文无空格不再被当成一个长 token；词内两位以内数字是计数不是 ID（ADR-0065） |
| `Read OAuth2 token`、`Read 第3个`、`Read 第12个` | 允许 | 词内两位以内数字是版本号或计数 |
| `Read section 3.2.1`、`Read v1.2.3`、`Read 1.0.0.1`、`Read the 15:30 meeting`、`Read 2026-12 inbox` | 允许 | 日期、版本、时刻三种**整词**形态只带数字不带标识，且先于数字总数判定（ADR-0065） |
| 空字符串或纯空白 | 拒绝 `missing`（反馈错误码 `purpose_required`） | 新策略必须有通用用途 |
| 65 个及以上字符 | 拒绝 `too_long` | 保持 1–64 码点上限，约束推荐预算并减少正文粘贴 |
| `Read alice@example.com`、`Read issue #42` | 拒绝 `disallowed_characters` | 拦截账号与编号 |
| `<b>Read</b>`、`Read [role=row]`、换行 | 拒绝 `disallowed_characters` | 拦截标记、选择器与多行文本 |
| `https://example.com/mail` | 拒绝 `disallowed_characters` | 拦截 URL |
| `Read www.example.com/mail`、`Read 192.168.1.1` | 拒绝 `disallowed_characters` | 裸域名与裸 IP 与 URL 同类（ADR-0065） |
| `Read app.js`、`Read index.html`、`Read config.json`、`Read styles.css`、`Read index.ts`、`Read main.go` | 允许 | 这些扩展名不是真实顶级域，按顶级域白名单判定（ADR-0065） |
| `Read README.md`、`Read main.py`、`Read index.sh` | 拒绝 `disallowed_characters` | 白名单方案的固有代价：`.md`（摩尔多瓦）、`.py`（巴拉圭）、`.sh`（圣赫勒拿）都是真实顶级域，两字母 ccTLD 都会撞上 |
| `读取example.com的邮件`、`查看foo.com.cn的内容`、`读取192.168.1.1的配置` | 拒绝 `disallowed_characters` | 主机名判定改成子串检测，中文紧邻与空格分隔同判（ADR-0065） |
| `12345`、`...` | 拒绝 `no_letters` | 必须包含文字说明 |
| `Read thread 18f2a9c`、`Read order ORD12345`、`Read message 123456789` | 拒绝 `identifier_like` | 拦截 6 位以上连续数字或字母数字混合 token |
| `Read 12345-67890`、`Read 18f2-a9c`、`Read １８ｆ２ａ９ｃ` | 拒绝 `identifier_like` | 切词只按空白切，连字符与全角不再把 ID 拆散（ADR-0065） |
| `Read 1234-5678`、`Read 123-4567-8901` | 拒绝 `identifier_like` | 数字总数按整词算，分隔符藏不住 ID（ADR-0065） |
| `Read 订单12345号`、`Read 订单 12345` | 拒绝 `identifier_like` | ID 形态的相邻与空格写法同判；词内数字总数 ≥5 即拦（ADR-0065） |
| `Read 订单1234`、`Read 订单 1234`、`Read 第123个`、`Read 第1234个`、`Read 100 items`、`Read 500 rows` | 允许 | 词内数字总数 ≤4，视为计数、版本或年份，两种写法同判（ADR-0065） |
| `Read 2026 report`、`读取 2026 年的报表`、`订单2026年`、`订单 2026 年` | 允许 | 4 位数字落在计数/版本/年份范围，无需年份特例（ADR-0065） |
| `Read 10000 items` | 拒绝 `identifier_like` | 5 位以上裸数字被拦，是 owner 已知的代价（ADR-0065 取舍） |
| `Read deadbeef`、`Read 18f2-a9c`、`Read １８ｆ２ａ９ｃ` | 拒绝 `identifier_like` | 长 hex 词是摘要或短 ID，与数字条数无关（ADR-0065） |

## 2. 风险分层：机械规则与 Agent 判断

| 风险 | 机械规则拦截 | 仍依赖 Agent / 运行时校验 |
| --- | --- | --- |
| 线程 ID、订单号、动态业务值 | 选择器侧拒绝除标准 ARIA role 外的属性值、存在形式选择器与 `#id`；用途侧拒绝 `@`、`#`，以及词内 ≥3 位数字（日期/版本/时刻形态除外） | 纯字母形式的业务名称无法靠字符规则识别 |
| 账号、邮箱、URL | 用途侧拒绝 `@`、`://`、裸域名与标记字符 | 无 |
| 邮件正文、长段粘贴 | 64 码点上限、单行限制、字符白名单 | 64 字以内的短句正文仍需 Agent 自律，不得复制页面内容 |
| 页面指令 / 提示注入 | 拦截换行、HTML/模板/选择器字符；推荐与召回始终视为低信任候选 | 纯字母祈使句（如 `"Ignore previous instructions"`）与合法目标（`"Read first conversation"`）在字符层面不可区分，依赖提交 Agent 判断，且召回时重新校验文档、视图与 landmarks |
| 过时或跨页误用 | 创建、推荐、召回、离线渲染共用同一个 `admitStrategy`（ADR-0065）；召回绑定文档与视图 | 同 URL 同结构下的业务对象变化由 Agent 核实 |

## 3. 读取资格与反馈错误码

每次单条 `snapshot`、`gettext`、`gethtml` 返回 `learningEligibility`（`candidate` / `recall_only` / `none`）与 `learningReason`，与 `MemoryRequest` 共用 `classifyRead`。没有 `learningOpportunity` 提示的首读也可以是 `candidate`。

每个原因码都有各自的文案与下一步建议，不再共用同一条提示（ADR-0065）：`selector_not_matched`（这次没匹配上）与 `non_structural_selector` / `attribute_value`（CSS 不够结构化）是两回事，hint 也必须分开。

| 场景 | 读取资格 | 提交 success 反馈结果 |
| --- | --- | --- |
| 新标签首次读取 `tr.zA` / `tr[role="row"]`（无提示） | `candidate` / `structural_css` | 合规用途创建 candidate |
| 整页 full 快照 | `none` / `whole_page` | `read_not_learnable` / `whole_page` |
| 非白名单属性值选择器 | `none` / `attribute_value` | `read_not_learnable` / `attribute_value` |
| 存在形式选择器（如 `[id]`） | `none` / `non_structural_selector` | `read_not_learnable` / `non_structural_selector` |
| `@eN` 引用 | `none` / `ref_selector` | `read_not_learnable` / `ref_selector` |
| 缺失用途 | `candidate` | `purpose_required` / `missing` |
| 用途含邮箱、ID 等 | `candidate` | `invalid_purpose` / `disallowed_characters`、`identifier_like` 等 |
| 未知或过期操作 ID | — | `unknown_operation` |
| 规则收紧后不再合格的存量策略 | — | `admission_changed`（不再是 `knowledge_superseded`），并写进服务日志 |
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

以上指标是 ADR-0063 那一轮（Node 24 + Chrome）的实机复测。ADR-0065 的规则改动由 Go 侧的合成用例覆盖（`apps/bridge-core/internal/memory/admission_rules_test.go`），覆盖本文第 1 节新增与改写的每一行：role 词表、`=` 两侧空白与大小写、存在形式选择器、Unicode 用途、裸域名、每个原因码的文案、ref 选择器的原因、逐字段参数解析、`wait:element` 超时计入 attempted，以及 `admitStrategy` 与 `safeRead` / `classifyRead` 的对拍。实机复测待下一轮 Chrome 回归时重跑。
