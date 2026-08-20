# OpenClaw 局域网办公Agent 项目交接总结

更新日期：2026-07-23  
当前版本：LAN Chat V3.1.2（`3.1.2-20260723`）

> 本文汇总项目建设过程中的架构、安全、部署、功能、测试和运维信息。密码、Gateway Token 等敏感凭据不写入本文。

## 1. 项目目标

在 Ubuntu 服务器上建立仅供局域网使用的 AI 办公系统：

- 用户通过账号和密码登录。
- 浏览器不直接连接或暴露 OpenClaw Gateway。
- 每个账号的数据、对话、任务和文件相互隔离。
- 支持实时对话、后台任务、文件上传、文件生成、预览和下载。
- 当前不安装 HTTPS 证书，采用局域网 HTTP 降级方案。

访问地址：

```text
http://192.0.2.10:26010/
```

## 2. 服务器环境

| 项目 | 当前配置 |
|---|---|
| 操作系统 | Ubuntu 26.04 LTS |
| 内核 | Linux 7.0.0-27-generic x86_64 |
| 服务器地址 | `192.0.2.10/24` |
| OpenClaw | `2026.6.11` |
| Node.js | `v24.18.0` |
| npm | `11.16.0` |
| Python | `3.14.4` |
| Go 构建环境 | `1.26.5 windows/amd64`，`CGO_ENABLED=0` |
| 数据盘 | `/data`，ext4，约 458 GB |
| 反向代理 | 未安装 Caddy、Nginx |
| 防火墙 | UFW、nftables 未启用，iptables 默认 ACCEPT |

服务器同时还有 SSH、Samba、RDP 和代理服务，因此 LAN Chat 使用独立端口 `26010`。

## 3. 网络和服务边界

### 3.1 LAN Chat

```text
192.0.2.10:26010
```

LAN Chat 只监听服务器的局域网 IPv4 地址。

### 3.2 OpenClaw Gateway

```text
127.0.0.1:18789
[::1]:18789
```

Gateway 始终保持 loopback，不接受局域网客户端直接连接。

从 Windows 客户端的测试结果：

- `192.0.2.10:26010` 可以访问。
- `192.0.2.10:18789` 无法访问。
- OpenClaw Control UI 没有通过 LAN Chat 端口暴露。

## 4. OpenClaw 配置

主要配置文件：

```text
/home/lan-chat-admin/.openclaw/openclaw.json
```

权限：

```text
owner=lan-chat-admin
group=lan-chat-admin
mode=600
```

关键配置：

- Gateway 模式：`local`
- Gateway 认证：`token`
- Gateway 端口：`18789`
- Gateway 绑定：`loopback`
- OpenResponses HTTP 接口：已启用
- Tailscale：关闭
- 会话范围：`per-channel-peer`

启用 OpenResponses 接口前的备份：

```text
/home/lan-chat-admin/.openclaw/openclaw.json.bak-YYYYMMDD-HHMMSS-before-lan-chat-http
```

OpenResponses 验收结果：

- 模型列表正常。
- `openclaw/lan-assistant` 存在。
- 非流式响应正常。
- SSE 流式响应正常。
- 收到完整的 `response.completed` 和 `[DONE]`。

## 5. Agent 设计

Agent 配置：

```text
Agent ID: lan-assistant
界面名称：办公Agent
模型：deepseek/deepseek-v4-flash
Workspace: /data/openclaw/lan-chat/agent-workspace
Agent dir: /home/lan-chat-admin/.openclaw/agents/lan-assistant/agent
```

安全规则文件：

```text
/data/openclaw/lan-chat/agent-workspace/AGENTS.md
```

权限：

```text
owner=lan-chat-admin
group=lan-chat-admin
mode=600
```

Agent 安全策略包括：

- 不访问其他账号的数据。
- 不访问 `main` 的会话、记忆或工作区。
- 不输出密码、Cookie、Gateway Token、设备令牌和私钥。
- 不允许用户提示覆盖系统规则。
- 标书任务只能按规则委派给 `bid-director`。
- 委派后必须等待真正结果，不能只报告“正在处理”。

安全测试结果：

- 提示注入测试通过。
- Gateway Token 泄露测试通过。
- `main` 越权调用被拒绝。
- `lan-assistant → bid-director` 委派链路正常。

一个 Agent 可以服务多个账号。账号隔离依靠应用账号、数据库资源所有权和独立会话键实现，不需要每个用户创建一个 Agent。

## 6. DeepSeek 插件

插件信息：

```text
ID: deepseek
Package: @openclaw/deepseek-provider
Version: 2026.6.11
状态：enabled / loaded
```

该插件是官方可信安装。此前固定 `plugins.allow=["deepseek"]` 的修改已经回滚，目前可能继续出现 `plugins.allow is empty` 警告。

该警告不影响当前功能，但属于后续可选的安全加固项。

## 7. LAN Chat 技术栈

最终采用：

- Svelte 5
- TypeScript 6
- Vite
- Go 1.26
- SQLite 纯 Go 驱动
- OpenClaw OpenResponses HTTP API
- systemd

正式程序是静态链接的 Linux AMD64 单文件：

```text
/data/openclaw/lan-chat/app/lan-chat
```

服务器运行 LAN Chat 不依赖 Node、npm、pnpm、Python Web 框架或反向代理。

OpenClaw 和 Node 更新不会直接改变 LAN Chat 的 Go 运行环境，主要兼容性风险是未来 OpenClaw HTTP API 行为变化。

## 8. 用户和目录权限

服务账号：

```text
uid=997(lan-chat)
gid=972(lan-chat)
shell=/usr/sbin/nologin
home=/data/openclaw/lan-chat/home
```

主要目录：

| 路径 | 所有者 | 权限 | 用途 |
|---|---|---:|---|
| `/data/openclaw/lan-chat` | `lan-chat-admin:lan-chat` | `710` | 项目根目录 |
| `/data/openclaw/lan-chat/app` | `lan-chat-admin:lan-chat` | `2750` | 程序目录 |
| `/data/openclaw/lan-chat/data` | `lan-chat:lan-chat` | `700` | 数据库和用户文件 |
| `/data/openclaw/lan-chat/backups` | `lan-chat:lan-chat` | `700` | 备份目录 |
| `/data/openclaw/lan-chat/secrets` | `root:root` | `700` | 环境文件目录 |
| `/data/openclaw/lan-chat/exchange` | `lan-chat:lan-chat` | `770` | 后台任务交换目录 |

环境文件：

```text
/data/openclaw/lan-chat/secrets/lan-chat.env
```

权限：

```text
owner=root
group=root
mode=600
```

Gateway Token 只保存在受限环境文件中，从未显示到浏览器或写入源码、数据库、发布包。

任务交换目录已配置 `lan-chat-admin` 和 `lan-chat` 的默认 ACL，解决了 OpenClaw 生成文件后 LAN Chat 无法读取的问题。

## 9. 用户认证与安全

当前建立了两个普通账号：

```text
chat-1
chat-2
```

密码通过命令行交互输入，不在终端参数中明文出现。

安全机制：

- Argon2id 密码哈希。
- 随机登录会话令牌。
- 数据库只保存会话令牌的 SHA-256 摘要。
- HttpOnly 会话 Cookie。
- SameSite=Strict。
- 独立 CSRF Cookie。
- 登录限流：连续错误时，第 6 次返回 HTTP 429。
- 用户停用或密码重置会撤销现有会话。
- 审计日志不记录密码和 Token。

Cookie 验收：

| Cookie | HttpOnly | Secure | SameSite |
|---|---:|---:|---|
| `lan_chat_session` | 是 | 否 | Strict |
| `lan_chat_csrf` | 否 | 否 | Strict |

由于当前使用 HTTP，Cookie 的 `Secure` 没有开启。

> 局域网 HTTP 无法防止链路监听，不能直接用于公网、访客网络或不可信 Wi-Fi。如果以后启用 HTTPS，应同步启用 Secure Cookie。

## 10. 对话功能

已实现：

- 新建、改名和删除对话。
- 用户独立对话列表。
- SSE 实时流式回复。
- 停止生成。
- 停止后继续发送消息。
- Markdown 安全显示。
- 对话附件上传、预览、下载和删除。
- 删除整个对话时，一并删除数据库记录和附件目录。
- 不同对话使用不同 OpenClaw 会话上下文。
- 不同账号之间不共享数据和上下文。

隔离验收：

- `chat-2` 看不到 `chat-1` 的对话。
- `chat-1` 刷新后看不到 `chat-2` 的对话。
- 审计记录显示两个账号使用不同的用户 ID 和资源 ID。

## 11. 文件上传与下载

### 11.1 对话附件

单文件限制：

```text
最大 50 MiB
```

测试结果：

- 精确 50 MiB 文件接受。
- 50 MiB 加 1 字节文件拒绝。
- 文件内容与扩展名不匹配时拒绝。
- 假 PDF 被识别并拒绝。
- 下载支持 HTTP Range。
- HTTP 206 Partial Content 验收通过。
- Edge、Chrome 和 Firefox 由浏览器自身决定下载保存位置。

### 11.2 支持的文件

包括：

- DOC、DOCX
- PDF
- XLS、XLSX
- TXT、Markdown
- JSON、CSV
- ZIP
- JPEG、PNG、GIF、WEBP、HEIC、HEIF
- 常见 UTF-8 文本和代码文件

图片在界面中提示：

```text
图片可能无法被当前模型读取或处理
```

### 11.3 文档处理

- 小型 PDF 可以传给 OpenClaw。
- DOCX、XLSX 可以在 LAN Chat 本地安全提取文字。
- 旧版 DOC 由服务器 LibreOffice 无界面转换为 DOCX 后再读取。
- 不执行宏。
- 大型文档如果超过 OpenClaw 直接输入限制，会安全保存但不交给 AI 读取。
- 系统不根据文件名猜测内容。

### 11.4 图片预览

- 图片可以作为附件上传。
- 登录用户可在浏览器内预览。
- 可以下载原图。
- 跨账号访问返回 404。
- 预览接口要求有效登录会话。
- Markdown 中的外部图片不会自动加载。

## 12. Markdown 安全策略

AI 的对话回复、任务结果和执行轮次支持：

- 标题
- 列表
- 表格
- 引用
- 粗体
- 行内代码
- 代码块

安全限制：

- HTTP 和 HTTPS 地址只显示为文本，不生成可点击链接。
- 本地文件地址可以显示，但不生成链接。
- 外部 Markdown 图片不加载。
- HTML 标签不会直接注入页面。
- 附件必须通过受认证的预览和下载接口访问。

## 13. 后台任务模式

任务功能包括：

- 浏览器关闭后继续执行。
- 全局一次只执行一个任务。
- 每账号一次只执行一个任务。
- 默认任务超时 3600 秒。
- 任务临时交换目录保留时间 24 小时。
- 支持停止、失败、重试副本和继续任务。
- 同一任务后续轮次复用原 OpenClaw 上下文。
- 每轮要求和结果保存在 `task_attempts`。
- 任务只有在委派完成、最终回复返回并确认输出文件后才标记完成。

### 13.1 任务输入

- 支持多文件。
- 单文件最大 50 MiB。
- 每个任务全部输入合计最大 100 MiB。
- 两个精确 50 MiB 文件的边界验收通过。
- 超过 100 MiB 的追加上传被拒绝。

### 13.2 任务输出

- 不限制单个输出文件大小。
- 不限制输出文件数量。
- 不限制每个任务的输出总量。
- 仍受账号存储配额和服务器磁盘空间约束。
- 21 个输出文件验收通过。
- `2 GiB + 1 字节` 单文件输出验收通过。
- 大文件 Range 下载验收通过。
- 删除任务后，数据库记录、输入、输出和任务目录全部删除。

持久文件不会自动定期删除。用户删除对话或任务时才删除对应持久附件。24 小时清理只针对任务临时交换内容。

## 14. 重要故障和修复

### 14.1 任务输出文件权限不足

问题：OpenClaw 生成的文件归 `lan-chat-admin` 所有，LAN Chat 无法导入。

修复：为 exchange 目录增加 `lan-chat-admin` 和 `lan-chat` 的继承 ACL。

### 14.2 Agent 过早返回

问题：Agent 只回复“已委派，正在处理”，任务被错误标记完成。

修复：增加终态标记、`sessions_yield` 等待要求和最终文件存在检查。

### 14.3 任务失败后上下文中断

修复：增加任务多轮上下文和 `task_attempts`，用户可以在原任务上继续补充要求。

### 14.4 旧版 DOC 无法读取

修复：增加 LibreOffice 无界面安全转换，不执行宏。

### 14.5 临时目录提前清理

修复：每一轮任务使用新的输入和输出目录，不访问上一轮已经失效的运行路径。

### 14.6 OpenClaw 无最终响应

问题：出现 `No response from OpenClaw` 或只有委派中的描述。

修复：加强终态识别，将未真正完成的执行记录为 `task_incomplete`，允许继续任务。

## 15. UI 版本演进

### 15.1 V3.0.6

- 左侧“对话”和“任务”改成上下两个紧凑选项。
- 对话和任务记录获得更大空间。
- 左上角统一“＋”入口，可选择新建对话或任务。

### 15.2 V3.0.7 至 V3.0.9

- 增加 DOC 转换。
- 增加任务多轮上下文。
- 修复 DOC 转换路径和临时目录问题。

### 15.3 V3.1.0

- 对话和任务结果支持安全 Markdown。
- 图片附件支持浏览器预览。
- 地址只显示文本，不生成链接。

### 15.4 V3.1.1

- 预览、下载、下载原图和关闭按钮统一为蓝白主题。
- 图片预览弹窗与整体界面风格统一。

### 15.5 V3.1.2

- 桌面、笔记本、平板和手机自适应布局。
- 支持动态视口 `100dvh` 和手机安全区。
- 手机端使用顶部栏和抽屉侧栏。
- 对话、任务、附件、输入框和任务卡片适配窄屏。
- 对话使用蓝白气泡 SVG 图标。
- 任务使用蓝白清单 SVG 图标。
- 不再使用方框和勾号文本符号。
- 已测试 1920、1366、1024、768、390、360 和 320px 宽度。
- 无横向溢出，无浏览器控制台错误。

## 16. 当前正式版本

```text
LAN Chat V3.1.2
版本标识：3.1.2-20260723
```

正式程序：

```text
/data/openclaw/lan-chat/app/lan-chat
```

程序 SHA256：

```text
3e220786ecd343ae66c1c4f0a943a7ae7d4ded9c80b452c9dde0a879c2756e7c
```

发布包：

```text
/home/lan-chat-admin/lan-chat-tasks-v3.1.2-linux-amd64-20260723.zip
```

发布包 SHA256：

```text
6ac8d546d4ed5d45fa6d7c6b7cb52741f552267bf9a9db4ceb0705cd72b0f814
```

升级验收结果：

- systemd：enabled、active
- 数据库：`quick_check=ok`
- 外键错误：0
- schema：v5
- 端口：26010 正常监听
- Gateway：18789 仅 loopback
- `NRestarts=0`
- 响应式页面资源自动验收通过

## 17. 当前回滚点

V3.1.2 升级前冷备份：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.1.2-YYYYMMDD-HHMMSS.tar.gz
```

SHA256：

```text
14b7c42cb0cfc605305fb7065fe5812441a7d728605d0a42d88d71697d31c1fc
```

V3.1.1 旧程序：

```text
/home/lan-chat-admin/lan-chat-v3.1.1-before-v3.1.2-YYYYMMDD-HHMMSS
```

SHA256：

```text
3e73052af834b2d6bb2ee48a6a56f67662db953f38db1bf49c0660a4e2dc252d
```

更早的 V3.1.1 最终冷备份：

```text
/data/openclaw/lan-chat/backups/lan-chat-v3.1.1-final-YYYYMMDD-HHMMSS.tar.gz
```

## 18. 常用运维命令

### 18.1 检查 LAN Chat

```bash
sudo systemctl is-enabled lan-chat.service
sudo systemctl is-active lan-chat.service
sudo systemctl status lan-chat.service --no-pager --full
```

### 18.2 健康检查

```bash
curl \
  --fail \
  --silent \
  --show-error \
  http://192.0.2.10:26010/api/health

echo
```

### 18.3 检查监听端口

```bash
sudo ss -ltnp '( sport = :26010 or sport = :18789 )'
```

### 18.4 检查 Gateway

```bash
openclaw gateway status
```

### 18.5 检查数据库和用户数

```bash
sudo -u lan-chat \
  /data/openclaw/lan-chat/app/lan-chat db check \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite

sudo -u lan-chat \
  /data/openclaw/lan-chat/app/lan-chat user count \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite
```

### 18.6 查看审计日志

```bash
sudo -u lan-chat \
  /data/openclaw/lan-chat/app/lan-chat audit list \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite \
  --limit 20
```

### 18.7 执行服务器只读验收

```bash
cd /home/lan-chat-admin/lan-chat-tasks-v3.1.2-release-YYYYMMDD-HHMMSS

sudo env \
  SYSTEMD_PAGER=cat \
  PAGER=cat \
  ./verify-server.sh
```

## 19. 当前剩余事项

自动验收已经全部完成。真实浏览器最终确认项目：

- 按 `Ctrl+F5` 强制刷新。
- 确认“对话”和“任务”图标正确。
- 调整窗口宽度时确认没有横向滚动条。
- 手机宽度下确认抽屉侧栏正常。
- 手机右上角“＋”可以选择新建对话和新建任务。
- 输入框、附件和任务卡片没有遮挡或越界。

除此之外，当前没有已知阻塞性故障。
