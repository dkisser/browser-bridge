# Gmail 空白组反馈失败排查

[在线盲测前两行](16-gmail-live-auto.jsonl)均为成功读取后提交新策略失败。CLI 的 JSON 标准输出均长 151 字符，包含末尾换行。原测试没有保留用途、选择器、反馈所引用的操作或错误正文，临时服务数据已清理。

## 可复现的共同错误

同版本 Go 服务、CLI 和 Chrome 内容脚本，在本地模拟表格上通过测试消息转发执行。两个选择器命中同一行，返回的 innerHTML 完全相同。每次 gethtml 前均执行全页 full 快照。反馈均使用 success。

| 操作 | 用途 | CLI 字符 | 结果 |
|---|---|---:|---|
| `gethtml 'tr[role="row"]'` | Read first conversation | 151 | CSS 能读取，属性值选择器不允许学习 |
| 整页 snapshot 的操作 ID | Read first conversation | 151 | 缺少可复用的结构选择器 |
| 不存在的操作 ID | Read first conversation | 85 | 未知或过期 |
| `gethtml tr.zA` | 省略、含句号、含数字、65 个字母，分别测试 | 151 | 用途校验失败 |
| 同一条 `gethtml tr.zA` 的操作 ID 重试 | Read first conversation | 106 | candidate |

所有 151 字符的案例均返回以下内容。

```json
{"status":"error","error":"command_failed","message":"discovery requires a structural CSS read and a short generic purpose (letters and spaces only)"}
```

[MemoryRequest](../../../apps/bridge-core/internal/memory/knowledge.go) 将操作资格和用途格式合并判断。用途去除首尾空白后允许 1–64 个 Unicode 字母、空格、下划线或连字符。读取需要命中受支持的结构 CSS，具备有效页面身份，且未带 expected。页面读取成功并不保证能保存为策略。

## 两次失败的区别

- 第一次 gethtml 为 4,189 字符，与召回组同长度。此前 full 快照更大。若返回内容相同，本次可能未获得学习提示，优先检查选择器是否符合规则。
- 第二次 gethtml 为 4,266 字符。运行时核对过该次读取使用 `tr.zA`。模拟实验中，带学习提示的 CLI 输出 362 字符，不带提示为 285 字符，恰好相差 77。若第二次确实有提示且反馈引用本次读取，读取资格已经通过，应优先检查用途。若引用了之前的整页操作，也会得到同一错误。

长度匹配支持以上推断，无法还原当时的参数。建议将读取不合格、用途缺失和用途格式错误拆成不同原因码，盲测只保存原因码、是否有学习提示、反馈是否指向刚才的读取，不记录用途原文或邮件数据。
