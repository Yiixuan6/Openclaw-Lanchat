# LAN Chat V3 任务模式升级说明

本文件用于把已运行的 V2 文件上传版升级到 V3。V3 新增账号隔离的后台任务、任务输入、
大文件输出导入和浏览器标准下载。升级不会修改 OpenClaw Gateway 的 loopback 绑定。

> 重要：数据库从 schema version 3 升级到 4 后，V2 二进制不能继续使用该数据库。
> 回滚必须同时恢复升级前的 V2 二进制和数据库/数据目录备份。

## 1. 升级前备份

先记录发布包 SHA256，再在服务器上短暂停止服务并备份完整数据目录：

```bash
stamp="$(date +%Y%m%d-%H%M%S)"
sudo systemctl stop lan-chat.service
sudo tar --xattrs --acls -czf \
  "/data/openclaw/lan-chat/backups/lan-chat-before-v3-${stamp}.tar.gz" \
  -C /data/openclaw/lan-chat data
sudo cp -a /data/openclaw/lan-chat/app/lan-chat \
  "/home/lan-chat-admin/lan-chat-v2-before-v3-${stamp}"
sudo systemctl start lan-chat.service
```

确认备份可读并登记哈希：

```bash
sudo gzip -t "/data/openclaw/lan-chat/backups/lan-chat-before-v3-${stamp}.tar.gz"
sudo sha256sum "/data/openclaw/lan-chat/backups/lan-chat-before-v3-${stamp}.tar.gz"
sha256sum "/home/lan-chat-admin/lan-chat-v2-before-v3-${stamp}"
```

## 2. 创建任务交换目录

`lan-chat` 服务创建一次性任务目录，`lan-chat-admin` 仅通过精确 ACL 读写这些目录。不要把
`lan-chat-admin` 加入 `lan-chat` 组，也不要给 `/data/openclaw/lan-chat/data` 增加权限。

```bash
sudo install -d -o lan-chat -g lan-chat -m 0770 \
  /data/openclaw/lan-chat/exchange

sudo setfacl -m u:lan-chat-admin:rwx,m:rwx \
  /data/openclaw/lan-chat/exchange

sudo setfacl -d -m u::rwx,u:lan-chat:rwx,u:lan-chat-admin:rwx,g::rwx,m::rwx,o::--- \
  /data/openclaw/lan-chat/exchange

getfacl -p /data/openclaw/lan-chat/exchange
```

预期包含 `user:lan-chat-admin:rwx`、`default:user:lan-chat:rwx` 和
`default:user:lan-chat-admin:rwx`，目录属主为 `lan-chat:lan-chat`，模式为 `770`。
`default:user:lan-chat:rwx` 不能省略：OpenClaw 以 `lan-chat-admin` 创建输出文件后，
`lan-chat` 服务需要依靠这条继承 ACL 读取并安全导入文件。

## 3. 更新环境文件

使用 `sudoedit`，不要显示 Gateway 令牌：

```bash
sudoedit /data/openclaw/lan-chat/secrets/lan-chat.env
```

在现有内容后添加：

```env
LAN_CHAT_TASKS_ENABLED=true
LAN_CHAT_TASK_GLOBAL_CONCURRENCY=1
LAN_CHAT_TASK_USER_CONCURRENCY=1
LAN_CHAT_TASK_TIMEOUT_SECONDS=3600
LAN_CHAT_TASK_EXCHANGE_ROOT=/data/openclaw/lan-chat/exchange
LAN_CHAT_TASK_TEMP_RETENTION_HOURS=24
```

V3 当前固定使用全局并发 1、单用户并发 1。`LAN_CHAT_USER_STORAGE_QUOTA_BYTES` 同时统计
聊天附件、任务输入和任务输出；默认仍为每用户 20 GiB。

## 4. 原子切换程序和服务文件

在解压后的 V3 发布目录执行：

```bash
chmod 0750 ./lan-chat ./verify-server.sh
sudo install -o root -g lan-chat -m 0750 ./lan-chat \
  /data/openclaw/lan-chat/app/lan-chat.v3
sudo install -o root -g root -m 0644 ./lan-chat.service \
  /etc/systemd/system/lan-chat.service
sudo systemd-analyze verify /etc/systemd/system/lan-chat.service

sudo systemctl stop lan-chat.service
sudo mv /data/openclaw/lan-chat/app/lan-chat.v3 \
  /data/openclaw/lan-chat/app/lan-chat
sudo systemctl daemon-reload
sudo systemctl start lan-chat.service
```

首次启动在一个 SQLite 事务中执行 v3 到 v4 迁移。不要在迁移过程中中断电源。

## 5. 验收

```bash
sudo env SYSTEMD_PAGER=cat PAGER=cat ./verify-server.sh
```

然后分别用两个账号验证：

1. A 创建任务草稿，可上传多份常见文档、UTF-8 文本/代码、ZIP 以及 JPEG、PNG、GIF、WEBP、HEIC、HEIF；每个文件不超过 50 MiB，全部输入合计不超过 100 MiB。
   图片条目和上传区域必须显示“图片可能无法被当前模型读取或处理”；不把上传成功等同于模型已读取。
2. 点击开始后关闭浏览器，稍后重新登录，任务仍在运行或已经完成。
3. 任务输出可在 Edge、Chrome、Firefox 中下载；服务器支持 Range 续传。
4. B 看不到 A 的任务，直接访问 A 的任务或输出 URL 返回 404。
5. 运行中点击停止，状态变为“已停止”；服务重启导致的任务显示“已中断”。
6. 删除任务后，对应输入、输出文件和空目录一并删除。
7. 创建多个输出以及一个超过 100 MiB 的允许类型输出，确认没有任务专属数量或容量限制，且导入和下载不经过浏览器内存缓冲；账号总配额仍然生效。

## 6. 回滚

只有验收失败才执行。先停止服务，再恢复 V2 二进制和升级前完整数据备份。不能让 V2
二进制打开 schema v4 数据库。回滚属于破坏性操作，执行前需再次核对确切备份路径。
