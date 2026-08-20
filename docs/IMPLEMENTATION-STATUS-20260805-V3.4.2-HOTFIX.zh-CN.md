# V3.4.2 对话上下文与文件回传热修复状态

状态：候选包已实现并通过自动测试，待服务器 root 部署和真实浏览器验收。

已完成：

- 数据库权威历史回放与每轮隔离会话；
- 失败回复后的上下文恢复；
- 随机、短时、单轮限定的 artifact grant；
- `lan-artifact` 对 PNG、DOCX、XLSX 和文本类文件的安全输出；
- WebUI 附件导入和空输出警告；
- Go 全量测试、Python grant 安全测试和 Svelte 生产构建。

待部署后验收：

- 同一对话两轮唯一短语回忆；
- 浏览器刷新后继续追问；
- 模型请求失败后继续追问；
- 技术、办公、市场三个 Agent 分别生成 PNG、XLSX、DOCX 和 Markdown；
- 两个不同账号并发生成文件且互不可见。

安全边界：继续保持 OpenClaw `fs.workspaceOnly=true`、`exec` 仅允许 `lan-artifact`、禁止 elevated；grant 不允许改变目标目录，过期后拒绝使用。
