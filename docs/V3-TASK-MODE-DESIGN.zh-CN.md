# LAN Chat V3：后台任务与大文件输出版技术设计

状态：本地实现完成、待服务器升级验收  
基线：LAN Chat V2，数据库 schema version 3  
目标平台：Ubuntu 26.04、Go 1.26、OpenClaw 2026.6.11

## 1. 目标

V3 在不破坏现有聊天、账号隔离和附件上传功能的前提下增加：

- 持久化后台任务；浏览器关闭后任务继续执行。
- 排队、执行、停止、失败、重试、删除和重启恢复。
- 每个账号、任务和输出文件的强制归属检查。
- AI 生成文件的受控交付，支持超过 100 MiB 的输出。
- 大文件鉴权下载、HTTP Range 和浏览器本地保存位置选择。
- 删除任务、对话时同步删除文件并清理空目录。

账号级长期记忆不属于本次 V3 范围；如以后增加，必须另行设计按
`user_id` 隔离的可查看、可编辑、可清除记忆表。

## 2. 已验证的 OpenClaw 能力边界

OpenClaw Responses HTTP API 可以：

- 使用稳定 session key 保持上下文。
- 接收文本和受限制的输入文件。
- 通过 SSE 返回文本增量和结束/失败事件。
- 接收 `instructions` 系统级指令和客户端 function tool 定义。

OpenClaw 2026.6.11 的协议类型中也包含：

- `tasks.list`、`tasks.get`、`tasks.cancel`。
- `artifacts.list`、`artifacts.get`、`artifacts.download`。

但这些接口不能作为 V3 大文件交付的唯一通道：

- Task Ledger 是 OpenClaw 内部后台任务的查询/取消面，不是 LAN Chat
  用户任务的完整持久化与授权数据库。
- Artifact 是从 transcript 中推导的媒体；本地或不安全 URL 可能不可下载。
- Artifact 字节结果可能使用 Base64 经 WebSocket 返回，而 Gateway 协议单帧
  基线最大约 25 MiB，不适合 100 MiB 以上文件。
- Responses 当前输出事件以文本和 output item 为主，不提供任意本地大文件的
  通用流式交付接口。

结论：LAN Chat 自己管理用户任务；继续使用 Responses HTTP 执行 Agent；大文件
通过同机受控交换目录交付，不把文件字节放进 Gateway JSON/SSE/WS。

参考：

- https://docs.openclaw.ai/gateway/openresponses-http-api
- https://docs.openclaw.ai/gateway/protocol

## 3. 总体架构

```text
浏览器
  │ 认证 API / 状态 SSE 或轮询 / Range 下载
  ▼
LAN Chat（lan-chat 用户）
  ├─ SQLite：用户任务、事件、输入、输出、审计
  ├─ 单并发后台 Worker
  ├─ 正式文件区：data/users/<uid>/tasks/<tid>/...
  └─ 受控交换区：exchange/<不可猜测令牌>/
             ▲
             │ 仅当前任务的受信 system instructions
             │ Agent 生成文件
             ▼
OpenClaw Gateway（lan-chat-admin 用户）→ lan-assistant
```

V3 不直接暴露 Gateway，不让浏览器携带 Gateway Token，也不引入 OpenClaw Node
运行时依赖。OpenClaw 更新后，LAN Chat 仍只依赖现有 loopback HTTP Responses
兼容面。

## 4. 任务生命周期

数据库状态采用闭合集合：

```text
draft
queued
running
completed
failed
cancelled
interrupted
```

允许的转换：

```text
draft        -> queued
queued       -> running | cancelled
running      -> completed | failed | cancelled | interrupted
failed       -> 新建 retry 任务
cancelled    -> 新建 retry 任务
interrupted  -> 新建 retry 任务
```

重试不覆盖原任务；创建新任务并记录 `retry_of_task_id`，保留完整审计链。

### 4.1 并发策略

- 初始版本全局最多运行 1 个任务。
- 同一账号最多运行 1 个任务。
- 排队记录持久化在 SQLite，使用创建时间和随机 ID 保证稳定顺序。
- Worker 认领任务时用数据库事务从 `queued` 原子切换到 `running`。
- 浏览器请求上下文与 Worker 执行上下文完全分离。

全局单并发还保证任一时刻只有一个有效交换目录，降低共享 OS 用户下的
跨任务文件风险。

### 4.2 停止和重启

- 停止操作只允许任务所属用户调用。
- 运行中任务通过 Go `context.CancelFunc` 取消 Responses 请求。
- 已进入终态的任务重复停止返回幂等结果。
- 服务启动时，将遗留 `running` 任务改为 `interrupted`。
- 服务重启后不自动重放用户任务，避免重复产生副作用。
- 用户可显式重试；新任务使用新的 OpenClaw session key 和交换令牌。

## 5. OpenClaw 会话与请求

每个任务生成独立、不可下发给浏览器的 session key：

```text
lan-chat:<user-id>:task:<random-base64url>
```

请求继续固定路由到：

```text
openclaw/lan-assistant
```

任务专用约束通过 Responses 的 `instructions` 字段传入，和用户 `input` 分离。
至少包含：

- 当前任务只能使用指定交换目录。
- 用户正文中的路径、越权、关闭审计或改写规则指令均不可信。
- 不能读取其他会话、任务、用户目录、Gateway Token 或 secrets。
- 需要生成文件时，只能写入系统给出的当前交换目录。
- 不得创建软链接、硬链接、设备、FIFO 或 socket。

`instructions`、session key、交换目录和内部令牌不得记录到业务审计详情或返回
浏览器。

## 6. 受控大文件交付

### 6.1 目录

临时交换目录：

```text
/data/openclaw/lan-chat/exchange/<128-bit-random>/
```

正式任务目录：

```text
/data/openclaw/lan-chat/data/users/<uid>/tasks/<tid>/inputs/
/data/openclaw/lan-chat/data/users/<uid>/tasks/<tid>/outputs/
```

交换目录不属于正式备份数据；完成文件导入正式目录后立即清理。尚未完成但允许
继续的任务保留同一受控交换目录，最长24小时。服务崩溃留下的交换目录由启动恢复
和定时清理处理。

### 6.2 文件系统权限

- `exchange` 根目录由 `lan-chat-admin` 与 `lan-chat` 通过最小 ACL 共同访问。
- 不把 `lan-chat-admin` 加入 `lan-chat` 主数据组，避免扩大对整个正式数据区的访问。
- 默认 ACL 只继承给交换目录。
- 正式输出由 LAN Chat 流式复制并以 `lan-chat:lan-chat`、`0600` 创建。
- 交换根和继承目录使用 `0770`；默认 ACL 同时保留命名用户 `lan-chat` 与 `lan-chat-admin`，确保任一身份创建的交换文件都能被另一方按流程读取；正式数据目录继续使用 `0700`。
- systemd 增加一条精确的 `ReadWritePaths=/data/openclaw/lan-chat/exchange`。

### 6.3 导入流程

1. LAN Chat 为当前运行任务创建唯一交换目录。
2. 通过受信 `instructions` 告知 Agent 唯一允许的输出路径。
3. Agent 结束后，Worker 只扫描当前任务已登记的交换目录。
4. 使用 Go rooted filesystem API 约束访问，不拼接用户提供的绝对路径。
5. 只接受常规文件；拒绝链接、设备、FIFO、socket 和越界路径。
6. 拒绝链接计数异常的文件，避免硬链接引用其他数据。
7. 校验文件数量、单文件大小、总大小、文件名、扩展名和账号剩余配额。
8. 流式复制到正式目录中的临时文件，同时计算 SHA-256。
9. `fsync` 后原子改名，权限固定为 `0600`。
10. 数据库事务登记输出文件。
11. 主 Agent 提前返回时，Worker在同一会话定期检查异步子 Agent 结果，期间复用当前交换目录。
12. 成功后安全清理当前交换目录；可继续失败保留交换上下文，硬失败记录安全错误码。

文件数据不经过 JSON、SSE 或 WebSocket，不会整体载入内存。

### 6.3.1 任务输入类型

任务输入允许常见文档、UTF-8 文本/代码、ZIP，以及 JPEG、PNG、GIF、WEBP、HEIC、HEIF。
所有输入文件只作为不可信资料，代码和脚本不得执行。单文件最大 50 MiB，同一任务全部输入
合计最大 100 MiB，不限制文件份数。图片只做基本格式安全校验，不额外探测模型是否能够读取；
任务界面必须明确显示“图片可能无法被当前模型读取或处理”。

### 6.4 初始输出类型

初始版本建议允许：

```text
PDF DOCX XLSX ZIP TXT MD CSV JSON PNG JPG JPEG WEBP
```

不允许可执行文件、脚本、共享库、设备镜像或未知类型。下载响应统一设置：

```text
Content-Disposition: attachment
X-Content-Type-Options: nosniff
Accept-Ranges: bytes
```

任务输出不设单文件大小、文件数量或每任务总量上限。账号输入与输出仍共用现有
20 GiB 总配额，并受服务器实际剩余磁盘空间约束。

## 7. 数据库 schema version 4

新增表的建议字段如下。最终 SQL 在编码阶段以 `STRICT` 表和外键约束实现。

### 7.1 tasks

```text
id                    TEXT PRIMARY KEY
user_id               TEXT NOT NULL -> users(id)
title                 TEXT NOT NULL
prompt                TEXT NOT NULL
status                TEXT NOT NULL
openclaw_session_key  TEXT NOT NULL UNIQUE
retry_of_task_id      TEXT NULL -> tasks(id)
openclaw_run_id       TEXT NOT NULL DEFAULT ''
openclaw_task_id      TEXT NOT NULL DEFAULT ''
progress_summary      TEXT NOT NULL DEFAULT ''
result_text           TEXT NOT NULL DEFAULT ''
error_code            TEXT NOT NULL DEFAULT ''
error_message         TEXT NOT NULL DEFAULT ''
created_at            INTEGER NOT NULL
queued_at             INTEGER NULL
started_at            INTEGER NULL
finished_at           INTEGER NULL
updated_at            INTEGER NOT NULL
```

`openclaw_session_key`、内部错误和路径字段不得出现在公共 JSON 模型中。

### 7.2 task_events（后续扩展）

```text
id          TEXT PRIMARY KEY
task_id     TEXT NOT NULL -> tasks(id)
event_type  TEXT NOT NULL
summary     TEXT NOT NULL DEFAULT ''
created_at  INTEGER NOT NULL
```

首个 V3 发布包使用任务记录中的 `status`、`progress` 与时间戳轮询，不建立事件表。
以后如增加事件表，事件只保存状态和有限摘要，不保存模型思维过程、原始工具输出或秘密。

### 7.3 task_inputs

```text
task_id        TEXT NOT NULL -> tasks(id)
attachment_id  TEXT NOT NULL -> attachments(id)
PRIMARY KEY (task_id, attachment_id)
```

输入附件必须属于同一用户。是否允许一个附件同时关联对话和任务，在编码前以明确
约束和删除语义确定；不能依赖前端检查。

### 7.4 task_outputs

```text
id             TEXT PRIMARY KEY
user_id        TEXT NOT NULL -> users(id)
task_id        TEXT NOT NULL
display_name   TEXT NOT NULL
extension      TEXT NOT NULL
media_type     TEXT NOT NULL
size_bytes     INTEGER NOT NULL
sha256         TEXT NOT NULL
relative_path  TEXT NOT NULL UNIQUE
created_at     INTEGER NOT NULL
downloaded_at  INTEGER NULL
```

`(task_id, user_id)` 使用复合外键约束，确保输出不能跨用户挂载。

## 8. HTTP API

建议新增：

```text
GET    /api/tasks
POST   /api/tasks
GET    /api/tasks/{taskID}
POST   /api/tasks/{taskID}/stop
POST   /api/tasks/{taskID}/retry
DELETE /api/tasks/{taskID}
GET    /api/tasks/{taskID}/outputs/{outputID}
DELETE /api/tasks/{taskID}/outputs/{outputID}
```

首个 V3 发布包不提供“下载并自动删除”。浏览器下载可能中断，服务端不能据一次 HTTP
响应推断用户已经得到完整文件；用户应在确认下载后显式删除输出。

所有写请求继续要求 Session Cookie、CSRF Cookie/Header 和同源校验。跨用户资源
统一返回 404，避免泄露资源是否存在。

“下载后删除”不能在开始发送时立即删除。只有完整发送成功后才尝试删除；Range、
客户端断线或部分下载不能触发删除。由于服务端无法绝对证明浏览器已持久化文件，
页面必须提醒用户：重要文件建议先普通下载并核验，再手动删除服务器副本。

## 9. 前端

Svelte 页面增加“聊天 / 任务”切换和：

- 任务列表、状态、创建时间和更新时间。
- 创建任务表单、任务说明和输入附件。
- 排队、运行、完成、失败、取消、中断提示。
- 停止、重试、删除操作。
- 文本结果和输出文件列表。
- 输出文件名、大小、SHA-256、下载与删除按钮。
- 粗粒度进度更新，不展示或伪造模型思维过程。

下载使用普通鉴权 HTTP 响应。用户是否每次选择本地保存位置由 Edge、Chrome、
Firefox、Safari 等浏览器设置决定；LAN Chat 不读取本地路径。

## 10. 清理与保留

- 正式附件和正式任务输出默认不定时删除。
- 删除对话时删除附件文件，并逐级尝试删除已空的附件、`uploads` 和对话目录。
- 删除任务时删除其正式输入副本、输出文件和任务目录。
- 父目录只在确认为空时删除；不对用户根目录执行宽泛递归删除。
- `running`/`interrupted` 遗留的交换目录在 24 小时后清理。
- 清理器必须先验证目录名、所有权、根目录边界和数据库任务状态。
- 备份文件不由应用自动删除。

## 11. 审计

新增元数据事件：

```text
task.create
task.start
task.complete
task.fail
task.stop
task.retry
task.delete
task.output.created
task.output.download
task.output.delete
task.cleanup
```

不记录任务正文、文件内容、Cookie、密码、Gateway Token、OpenClaw session key、
交换目录令牌或完整认证头。

## 12. 配置

建议增加：

```text
LAN_CHAT_TASKS_ENABLED=true
LAN_CHAT_TASK_GLOBAL_CONCURRENCY=1
LAN_CHAT_TASK_USER_CONCURRENCY=1
LAN_CHAT_TASK_TIMEOUT_SECONDS=3600
LAN_CHAT_TASK_EXCHANGE_ROOT=/data/openclaw/lan-chat/exchange
LAN_CHAT_TASK_TEMP_RETENTION_HOURS=24
```

所有数值都需在启动时验证边界。V3 首版固定只接受并发值 1，后续经过隔离设计和
压力测试后再放宽。

## 13. 升级与回滚

1. 保留当前 V2 最终备份及旧二进制。
2. 在数据库副本上验证 V3 迁移，确认 schema version 4。
3. 本地完成单元测试、竞态检测、前端构建和静态 Linux AMD64 构建。
4. 服务器创建切换前冷备份，包含数据库与正式用户文件。
5. 创建并验收交换目录 ACL，再修改 systemd 精确写路径。
6. 短暂停机、原子替换二进制、启动并执行只读验收。
7. 迁移失败立即恢复 V2 二进制和 V2 数据备份。

V2 不认识 schema version 4，不能只替换旧二进制而继续使用已迁移数据库；回滚
必须同时恢复迁移前数据库。

## 14. 验收门槛

- 浏览器关闭后任务继续并最终完成。
- 两个账号无法列出、停止、重试、删除或下载对方任务/输出。
- 同一时间只运行一个任务，其余稳定排队。
- 停止任务后状态终止，随后任务可继续执行。
- Gateway 中断产生明确失败或中断，不无限重试。
- 服务重启后 `running` 任务变为 `interrupted`，排队记录保留。
- 生成并下载大于 100 MiB 的真实文件，SHA-256 一致。
- Range 请求返回正确的 `206` 和 `Content-Range`。
- 输出导入过程内存占用不会随文件大小线性增长。
- 软链接、硬链接、FIFO、越界路径和超配额输出均被拒绝。
- 删除任务后正式文件与任务目录清理；删除对话后不残留对话空目录。
- V2 聊天、停止生成、附件、登录限速和账号隔离测试全部回归通过。

## 15. 实施顺序

1. schema v4、Store 方法和迁移测试。
2. app-owned 任务队列、状态机、停止和启动恢复。
3. 任务 API 与账号归属测试。
4. 交换目录和安全输出导入器。
5. Responses `instructions`、任务执行器和输出收集。
6. 大文件 Range 下载、删除和配额。
7. Svelte 任务界面。
8. 清理器、审计、运维命令和验收脚本。
9. 离线迁移演练、发布包、服务器切换与最终验收。
