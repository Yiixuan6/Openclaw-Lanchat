# LAN Chat 部署说明（Ubuntu）

本文对应局域网 HTTP 降级方案：应用仅监听服务器 IPv4 地址
`192.0.2.10:26010`，OpenClaw Gateway 继续只监听
`127.0.0.1:18789`。HTTP 方案无法防止同一局域网中的链路窃听；不要在不受信任
的 Wi-Fi、访客网络或公网使用。以后启用 HTTPS 时，把
`LAN_CHAT_COOKIE_SECURE` 改为 `true`。

## 1. 发布文件

在 Windows 项目根目录执行：

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build-release.ps1 -SkipInstall
```

生成：

```text
release/lan-chat-tasks-v3.0.4-linux-amd64-20260721.zip
```

将压缩包上传到服务器临时目录，核对构建脚本输出的 SHA256 后再解压。

## 2. 安装文件

以下命令会修改 systemd，执行前必须再次确认。不要在尚未确认时运行。

确认服务用户存在：

```bash
id lan-chat
```

创建目录：

```bash
sudo install -d -o root -g lan-chat -m 0750 /data/openclaw/lan-chat/app
sudo install -d -o lan-chat -g lan-chat -m 0700 /data/openclaw/lan-chat/data
sudo install -d -o lan-chat -g lan-chat -m 0700 /data/openclaw/lan-chat/backups
sudo install -d -o root -g root -m 0700 /data/openclaw/lan-chat/secrets
sudo install -d -o lan-chat -g lan-chat -m 0770 /data/openclaw/lan-chat/exchange
sudo setfacl -m u:lan-chat-admin:rwx,m:rwx /data/openclaw/lan-chat/exchange
sudo setfacl -d -m u::rwx,u:lan-chat:rwx,u:lan-chat-admin:rwx,g::rwx,m::rwx,o::--- /data/openclaw/lan-chat/exchange
```

安装二进制：

```bash
sudo install -o root -g lan-chat -m 0750 ./lan-chat /data/openclaw/lan-chat/app/lan-chat
```

建立环境文件模板：

```bash
sudo install -o root -g root -m 0600 ./lan-chat.env.example /data/openclaw/lan-chat/secrets/lan-chat.env
```

使用 `sudoedit` 填写 Gateway 令牌。不要通过 `echo`、命令参数或聊天消息传递令牌：

```bash
sudoedit /data/openclaw/lan-chat/secrets/lan-chat.env
```

检查权限，但不要显示文件内容：

```bash
sudo stat --format='owner=%U group=%G mode=%a' /data/openclaw/lan-chat/secrets/lan-chat.env
```

预期：`owner=root group=root mode=600`。

附件相关配置的正式值如下；容量单位均为字节：

```env
LAN_CHAT_STORAGE_ROOT=/data/openclaw/lan-chat/data
LAN_CHAT_MAX_UPLOAD_BYTES=52428800
LAN_CHAT_MAX_MESSAGE_UPLOAD_BYTES=157286400
LAN_CHAT_USER_STORAGE_QUOTA_BYTES=21474836480
LAN_CHAT_ZIP_MAX_EXPANDED_BYTES=524288000
LAN_CHAT_ZIP_MAX_ENTRIES=2000
LAN_CHAT_ZIP_MAX_DEPTH=2
LAN_CHAT_TASK_EXCHANGE_ROOT=/data/openclaw/lan-chat/exchange
LAN_CHAT_TASK_TIMEOUT_SECONDS=3600
LAN_CHAT_TASK_TEMP_RETENTION_HOURS=24
```

V3.0.4 起任务输出不再使用 `LAN_CHAT_MAX_OUTPUT_BYTES`、`LAN_CHAT_MAX_TASK_OUTPUT_FILES`
和 `LAN_CHAT_MAX_TASK_OUTPUT_TOTAL_BYTES`；旧环境文件中即使保留这三项也会被忽略。

`LAN_CHAT_STORAGE_ROOT` 未设置时会自动使用 `LAN_CHAT_DB_PATH` 所在目录，因此现网旧
环境文件无需为兼容性强制修改。应用首次启动会自动创建
`/data/openclaw/lan-chat/data/.tmp` 和用户隔离目录，
权限为 0700；文件权限为 0600。现有 SQLite 数据库会在启动时依次事务升级到 schema v4，
升级前必须先做数据库和数据目录备份。

## 3. 安装 systemd 服务

```bash
sudo install -o root -g root -m 0644 ./lan-chat.service /etc/systemd/system/lan-chat.service
sudo systemctl daemon-reload
sudo systemctl enable --now lan-chat.service
```

检查状态：

```bash
systemctl status lan-chat.service --no-pager
sudo ss -ltnp '( sport = :26010 )'
curl --fail --show-error http://192.0.2.10:26010/api/health
```

## 4. 创建第一个用户

密码在终端隐藏输入，不进入 shell 历史：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user add \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite \
  --username first-user \
  --nickname "第一位用户" \
  --department market
```

`--nickname` 必须为 1–32 个字符；`--department` 必须是 `technology`、`business` 或 `market`。它们分别路由到
`lan-technology`、`lan-business` 和保持原 ID 的 `lan-assistant`。

浏览器访问：

```text
http://192.0.2.10:26010/
```

## 5. 网络边界

- 不修改 OpenClaw Gateway 的 loopback 绑定。
- 不开放 `18789`。
- 不设置路由器公网端口转发。
- `26010` 只绑定 `192.0.2.10`，不监听服务器公网 IPv6。
- 当前 UFW 不活动。启用或修改防火墙前，必须先为 SSH、Samba、RDP、代理和
  `26010/tcp` 制定完整规则并再次确认，不能直接启用 UFW。

## 6. 附件处理边界

- 浏览器与 LAN Chat 间允许单文件最大 50 MiB，采用流式上传。
- OpenClaw 2026.6.11 的 `/v1/responses` 单文件输入仍限制为 5 MiB，不能通过扩大
  LAN Chat 上传限制绕过。
- PDF 不超过 5 MiB时直接交给OpenClaw；DOCX/XLSX先在LAN Chat内限量提取文本。
- 大 PDF、XLS、ZIP 只安全保存和下载；DOC 使用 `/usr/bin/soffice` 无界面转换为 DOCX 并提取文字，宏不会执行。
- 所有文件内容均按未核验外部资料处理，不自动写入知识库，不执行宏和可执行内容。

## 7. V3 后台任务

- 任务关闭浏览器后继续运行；当前全局和单用户并发均为 1。
- 任务输入支持 DOC、DOCX、PDF、XLS、XLSX、PPTX、ZIP，常见 UTF-8 文本/代码，以及 JPEG、PNG、GIF、WEBP、HEIC、HEIF；每个文件不超过 50 MiB，每任务全部输入合计不超过 100 MiB，不限制文件份数。
- 图片只做基本格式安全校验，不探测模型可读性；界面显示“图片可能无法被当前模型读取或处理”。
- 生成文件不经过 OpenClaw JSON/SSE 传输，而是从一次性交换目录流式复制到账号隔离目录。
- 输出不设单文件、文件数量和每任务总量上限；所有输出仍受用户 20 GiB 总配额及服务器实际剩余空间约束。
- 只允许 PDF、DOCX、XLSX、ZIP、TXT、MD、CSV、JSON、PNG、JPG/JPEG、WEBP；拒绝链接、嵌套目录、可执行文件和扩展名伪装。
- 详细升级步骤见 `UPGRADE-V3.zh-CN.md`。
