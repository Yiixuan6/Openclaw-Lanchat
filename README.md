# 智联 Agent V3.4.3.1 输出文件热修复候选版

OpenClaw 局域网聊天前端。浏览器只连接本应用，OpenClaw Gateway 保持 loopback，
Gateway 令牌只存在于服务器受限环境文件中。

V3.4.3.1 修复 OpenClaw 2026.6.11 对 `lan-artifact` 绝对授权路径参数返回 `allowlist miss` 的问题，
改用安全轮次引用，同时保留短时 grant 校验和账号/对话/消息三级隔离。

V3.4.3 基于现网 V3.4.2，修复共享 LAN Agent 将成果写入公共工作区、导致网页无法登记和下载的问题，
并增加按登录账号及当前对话隔离的“输出文件”面板、单文件下载和多选 ZIP 下载。

V3.4.2 基于现网 V3.4.1，修复对话模式上下文在失败、刷新或 Gateway 重启后丢失，
以及安全权限开启后生成图片和办公文件无法回传 WebUI 的问题。数据库 schema 继续为 v7。

V3.3 在账号隔离的后台任务之外，增加同源免登录文档工具。文档工具默认在新标签页
打开，通过独立 Unix Socket worker 使用 LibreOffice 和 `pdftotext`，不接触
OpenClaw、LAN Chat 数据库、对话、任务或知识库。

当前技术栈：

- Svelte 5 + TypeScript 6 + Vite
- Go 1.26.5
- Python 3 标准库隔离 worker（无第三方 Python 包）
- OpenClaw OpenResponses HTTP API
- SQLite（纯 Go 驱动，无需 CGO）

当前功能：

- `/` 继续作为需要登录的智联 Agent，`/tools/pdf/` 提供免登录局域网文档工具；
- Agent 和文档工具共享同一地址与发布包，文档工具固定在新标签页打开；
- 文档工具保留浏览器端 PDF、图片和数字处理，并提供 DOC 转 DOCX、Word 转 PDF、
  本地文件转 Markdown；不提供网址转 Markdown；
- 用户名/密码登录、独立昵称显示、HttpOnly Cookie、CSRF 防护和登录限流；
- 管理员 CLI 创建、修改、列出、启停、重置和永久删除用户，并设置技术、办公、市场三种部门模式；
- Linux 账号管理菜单支持新建、修改账号和密码、单独修改昵称、列出和永久删除用户；修改用户名和密码时保持
  原用户 ID、部门以及历史数据不变，并撤销旧登录会话；永久删除前强制两次账号确认、
  最终确认和一致性数据库备份；
- 左下角账号区改为弹出菜单，集中提供“设置”和“退出”；设置页包含个人资料与个人记忆两类；
- 用户可自行修改昵称，并查看登录账号、部门和稳定用户 ID；
- 个人记忆支持 Markdown 编辑保存、清空、立即整理、自动整理开关、版本浏览和恢复；
- 每个账号使用 `/data/openclaw/lan-chat/data/users/<用户ID>/memory/MEMORY.md` 保存独立记忆，
  聊天和任务按当前认证用户加载；完整对话每累计 4 轮或空闲 5 分钟自动整理，明确“请记住”立即触发；
- 记忆正文限制 8 KiB，目录和文件分别使用 0700/0600 权限，采用安全路径、原子替换和历史版本；
- 用户独立对话、流式回复、停止、历史、改名和删除；每轮使用数据库内最近 48 条、最多 256 KiB 的已完成消息作为权威上下文，并使用隔离的 OpenClaw 会话执行；
- 对话流同时校验 `response.completed` 与最终 `done`，并使用 OpenClaw 最终文本快照修复缺失、重复或提前中断的增量内容；
- AI 在聊天中生成的 PNG 图表、Word、Excel 和文本文件使用当前轮次的短时随机 grant 写入独立交换目录，再经文件签名、配额、路径和链接安全校验绑定到对应 AI 消息；
- 脱敏审计、健康检查、一致性备份；
- Svelte 前端嵌入 Go 单文件，服务器运行时不需要 Node/npm。
- DOC、DOCX、PDF、XLS、XLSX、ZIP 安全上传，单文件最大 50 MiB；
- 文件按用户和对话隔离，流式落盘、SHA-256、扩展名/MIME/文件头复核；
- PDF（不超过 OpenClaw 5 MiB）直接读取，DOCX/XLSX 本地限量提取文字；
- 大 PDF、旧版 XLS 和 ZIP 只保存、下载并显示警告；旧版 DOC 使用服务器 LibreOffice 无界面转换为 DOCX 并提取文字，宏绝不执行。
- 后台任务支持同一任务连续执行：补充要求复用原 OpenClaw 会话，保留输入、输出与每轮结果；委派未真正结束时不会误标为完成。
- 后台任务全局串行执行，支持停止、中断恢复、重试副本和任务输入/输出生命周期管理；
- 任务输入支持多份常见文档、UTF-8 文本/代码、ZIP，以及 JPEG、PNG、GIF、WEBP、HEIC、HEIF；单文件最大 50 MiB、每任务输入合计最大 100 MiB；
- 图片只保证安全保存并提供给任务 Agent，界面明确提示“图片可能无法被当前模型读取或处理”；
- AI 对话回复、任务结果和执行轮次支持安全 Markdown 排版；输出中的网址和文件地址只显示为可复制文本，不生成链接，Markdown 外部图片不加载；
- 对话附件、任务输入和任务输出的图片可通过登录账号受控预览，跨账号访问继续返回 404；
- 界面支持桌面、笔记本、平板和手机自适应布局；窄屏使用抽屉导航，输入区兼容移动设备安全区；
- 对话与任务入口使用统一的蓝白主题 SVG 图标，不再显示方框或勾号文本符号；
- 任务输出不设单文件、文件数量和每任务总量上限，但仍受账号存储配额和磁盘空间约束；继续拒绝链接、嵌套目录、可执行文件和文件类型伪装。

Go 适配器位于 `internal/openclaw`。它只接受 loopback Gateway，并把经过服务器
白名单校验的账户部门固定路由到 `lan-technology`、`lan-business` 或
`lan-assistant`。适配器主动绕过 `HTTP_PROXY`，避免 Gateway 令牌被发送到代理。

## 本地检查

```powershell
go test -buildvcs=false ./...
go vet -buildvcs=false ./...

cd web
npm run check
npm run build
```

## 构建 Linux 发布包

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-release.ps1 -SkipInstall
```

产物：`release/lan-chat-tools-v3.4.3.1-linux-amd64-20260811.zip`。服务器部署、备份和验收分别见：

- `docs/DEPLOY.zh-CN.md`
- `docs/OPERATIONS.zh-CN.md`
- `docs/ACCEPTANCE.zh-CN.md`
- `docs/UPGRADE-V3.zh-CN.md`

工程不包含 OpenClaw 凭据或服务器配置。Gateway 令牌只允许在服务器运行时
通过受限环境文件注入，不能写入源码、浏览器存储或构建产物。

## 公开仓库配置说明

仓库中的 `192.0.2.10` 和 `lan-chat-admin` 都是文档示例，不代表真实服务器。
环境文件默认只监听 `127.0.0.1:26010`；需要提供局域网访问时，应在服务器的受限
环境文件中将 `LAN_CHAT_LISTEN` 设置为实际的局域网地址。

V3.4.3.1 部署脚本支持使用以下环境变量覆盖公开示例值：

- `LAN_CHAT_OPERATOR_USER`
- `LAN_CHAT_OPERATOR_GROUP`
- `LAN_CHAT_OPERATOR_HOME`
- `LAN_CHAT_STAGE_ROOT`
- `LAN_CHAT_ARTIFACT_PATH`
- `LAN_CHAT_HEALTH_URL`
- `LAN_CHAT_OPENCLAW_CLI`
- `LAN_CHAT_OPENCLAW_CONFIG`

不要把真实环境文件、SSH 配置、数据库、用户附件、运行日志、备份或访问令牌提交到仓库。

账户密码使用 Argon2id 保存，登录会话在浏览器中使用随机令牌，数据库只保存
令牌的 SHA-256 摘要。默认会话策略为 30 分钟空闲过期、12 小时绝对过期；
禁用用户、修改密码或切换部门会撤销该用户的全部现有会话。旧账户从 V3.1.2
升级时默认归入市场部门；已存在的对话和任务保持创建时绑定的 Agent。

文档以局域网 HTTP `192.0.2.10:26010` 为示例。HTTP 不能抵御局域网链路窃听，
不能用于访客网络或公网；启用 HTTPS 时必须同时把 Cookie Secure 选项设为 `true`。
