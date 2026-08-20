# LAN Chat 运维、备份与排障

## 用户管理

### WebUI 用户自助设置

用户登录后点击左下角头像或昵称，可打开账号菜单：

- “设置”进入个人资料和个人记忆；
- “退出”注销当前会话。

个人资料允许用户修改昵称，账号、部门和稳定用户 ID 只读。个人记忆支持 Markdown
保存、清空、立即整理、自动整理开关及历史版本恢复。所有写操作都要求当前登录会话、
同源请求和 CSRF 令牌，并使用版本号阻止多页面覆盖。昵称修改不撤销会话。

个人记忆正文继续位于
`/data/openclaw/lan-chat/data/users/<用户ID>/memory/MEMORY.md`，历史版本位于同目录
`revisions/`。WebUI 不接受用户名或昵称作为文件路径。

所有密码均为隐藏输入：

### Linux 终端账号管理界面

服务器已提供无需额外安装依赖的终端菜单，可新建、修改账号和密码、修改昵称、查看和永久删除用户：

```bash
lan-user
```

新建用户时，界面会要求输入用户名、必填昵称，并选择技术、办公或市场部门。密码由 LAN Chat
原生安全提示隐藏输入两次，不会作为命令参数、环境变量或 shell 历史保存。

修改用户时，只需输入原账号，不要求原密码。可以修改用户名和密码；用户 ID、
部门、昵称、个人记忆、历史对话、任务及文件归属保持不变。修改成功后，该用户的旧登录会话会被撤销。
单独修改昵称不会改变用户 ID、登录账号或记忆目录，也不会撤销当前登录会话。

永久删除用户会要求输入目标账号两次并再次确认。界面先在
`/data/openclaw/lan-chat/backups/user-delete-<账号>-<时间>/` 创建 root 专用的
SQLite 一致性备份和校验文件，再短暂停止 LAN Chat。删除范围包括该账号的登录会话、
对话、消息、任务、结果、附件元数据、个人记忆及其历史版本，以及
`/data/openclaw/lan-chat/data/users/<用户ID>/` 下的本地文件。部门 Agent、Agent
工作区、公共知识库、标书知识库和 OpenClaw 配置不在删除范围内。

### 命令行管理

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user add --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME --nickname NICKNAME --department technology
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user update --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username OLD_USERNAME --new-username NEW_USERNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user set-nickname --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME --nickname NEW_NICKNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user list --db /data/openclaw/lan-chat/data/lan-chat.sqlite
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user delete --db /data/openclaw/lan-chat/data/lan-chat.sqlite --storage-root /data/openclaw/lan-chat/data --username USERNAME --confirm-username USERNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user set-department --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME --department business
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user disable --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user enable --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user reset-password --db /data/openclaw/lan-chat/data/lan-chat.sqlite --username USERNAME
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user count --db /data/openclaw/lan-chat/data/lan-chat.sqlite
```

永久删除命令本身不会自动停服务、不会自动创建备份，日常操作必须优先使用终端账号
管理界面。只有在已经手工完成一致性备份、停止 `lan-chat.service` 并核对目标账号后，
才允许直接运行上述删除命令。数据库删除和文件系统清理不能组成同一个原子事务；如命令
报告“数据库记录已删除但本地文件清理失败”，不要重复删除，应保留现场并使用删除前备份
人工核对。

部门值只能是 `technology`、`business` 或 `market`。切换部门、停用用户或重置
密码都会撤销该用户的全部现有会话；新建对话和任务使用新部门 Agent，已有记录
继续使用创建时固定的 Agent，防止历史上下文跨部门。

公共知识库由 `main` 或服务器管理员人工审核，不使用 RAG。将资料放入
`/data/openclaw/lan-chat/公共知识库/已入库资料/` 并更新 `INDEX.md` 后，执行：

```bash
/data/openclaw/lan-chat/公共知识库/发布公共知识库.sh
```

该脚本只把 `INDEX.md` 和 `已入库资料/` 发布为三个部门工作区内的只读视图；
`用户上传待入库/` 与 `归档资料/` 不会暴露给部门 Agent。公共知识库不得用于正式
标书，正式标书仍只使用当前项目资料和 `/data/openclaw/bid-kb-workspace/知识库`。

## 脱敏审计

审计仅包含时间、事件类型、结果、用户 ID、资源 ID、客户端 IP 和错误码，不含
密码、Cookie、Gateway 令牌或消息正文：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat audit list --db /data/openclaw/lan-chat/data/lan-chat.sqlite --limit 100
```

## 在线备份

备份使用 SQLite `VACUUM INTO`，生成事务一致的独立文件，且拒绝覆盖已有文件：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat db backup \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite \
  --output /data/openclaw/lan-chat/backups/lan-chat-YYYYMMDD-HHMMSS.sqlite
```

检查备份：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat db check \
  --db /data/openclaw/lan-chat/backups/lan-chat-YYYYMMDD-HHMMSS.sqlite
```

将备份复制到受控的离线存储。备份包含密码哈希和聊天记录，必须按敏感资料保护。

SQLite 备份只包含附件、任务和输出元数据，不包含原文件。完整备份必须同时保存数据目录。
为保证数据库与文件目录一致，执行完整备份时短暂停止服务：

```bash
sudo systemctl stop lan-chat.service
sudo tar --xattrs --acls -czf /data/openclaw/lan-chat/backups/lan-chat-data-YYYYMMDD-HHMMSS.tar.gz \
  -C /data/openclaw/lan-chat data
sudo chown lan-chat:lan-chat /data/openclaw/lan-chat/backups/lan-chat-data-YYYYMMDD-HHMMSS.tar.gz
sudo chmod 0600 /data/openclaw/lan-chat/backups/lan-chat-data-YYYYMMDD-HHMMSS.tar.gz
sudo systemctl start lan-chat.service
```

确认服务恢复后，使用 `sha256sum` 登记备份哈希。数据目录可能很大，离线备份容量应
按每用户 20 GiB 配额规划。

## 附件存储与清理

附件实际文件位于：

```text
/data/openclaw/lan-chat/data/users/<用户ID>/conversations/<对话ID>/uploads/<附件ID>/
/data/openclaw/lan-chat/data/users/<用户ID>/tasks/<任务ID>/inputs/<文件ID>/
/data/openclaw/lan-chat/data/users/<用户ID>/tasks/<任务ID>/outputs/<文件ID>/
```

不要手工移动或改名。用户可以删除尚未随消息发送的附件；已经随消息发送的附件与
消息共同保留，删除所属对话时由应用删除。数据库只保存相对路径、大小和 SHA-256。

任务执行期间使用 `/data/openclaw/lan-chat/exchange/run_*` 一次性目录。成功、失败或停止后
应用会清理；异常停机遗留目录在超过 `LAN_CHAT_TASK_TEMP_RETENTION_HOURS` 后由下次启动
清理。不要把交换目录当作长期存储，也不要手工把其中内容移动到用户目录。

查看占用但不显示文件内容：

```bash
sudo du -sh /data/openclaw/lan-chat/data/users
sudo find /data/openclaw/lan-chat/data/users -type f -printf '%s\n' | awk '{sum += $1} END {print sum " bytes"}'
```

## 恢复

恢复会覆盖当前数据库，必须先得到确认并保留当前副本：

```bash
sudo systemctl stop lan-chat.service
sudo install -o lan-chat -g lan-chat -m 0600 /PATH/TO/VERIFIED-BACKUP.sqlite /data/openclaw/lan-chat/data/lan-chat.sqlite.restored
sudo mv /data/openclaw/lan-chat/data/lan-chat.sqlite /data/openclaw/lan-chat/backups/lan-chat.sqlite.before-restore
sudo test ! -e /data/openclaw/lan-chat/data/lan-chat.sqlite-wal || sudo mv /data/openclaw/lan-chat/data/lan-chat.sqlite-wal /data/openclaw/lan-chat/backups/lan-chat.sqlite-wal.before-restore
sudo test ! -e /data/openclaw/lan-chat/data/lan-chat.sqlite-shm || sudo mv /data/openclaw/lan-chat/data/lan-chat.sqlite-shm /data/openclaw/lan-chat/backups/lan-chat.sqlite-shm.before-restore
sudo mv /data/openclaw/lan-chat/data/lan-chat.sqlite.restored /data/openclaw/lan-chat/data/lan-chat.sqlite
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat db check --db /data/openclaw/lan-chat/data/lan-chat.sqlite
sudo systemctl start lan-chat.service
```

确认恢复正常后再处理备份目录中的旧数据库文件；不要在服务运行时手工复制或替换
SQLite 主文件、`-wal` 或 `-shm` 文件。

## 常见故障

查看服务日志：

```bash
journalctl -u lan-chat.service -n 200 --no-pager
```

`/api/health` 显示 `openclaw: unavailable`：

```bash
openclaw gateway status
ss -ltnp '( sport = :18789 )'
```

确认 Gateway 仍为 loopback，再检查环境文件中的令牌是否与当前 Gateway 匹配。
日志不应打印令牌。

页面能打开但无法登录：检查系统时间、数据库权限和登录限流。连续失败 5 次后，同一
IP 或账号会被限制 15 分钟。

上传返回 `file_type_mismatch`：文件扩展名、浏览器声明的 MIME 与文件实际结构不一致。
不要通过改扩展名绕过；应从可信软件重新导出。

上传返回 `unsafe_archive`：ZIP含路径穿越、加密条目、超过2000个条目、展开后超过
500 MiB、压缩比异常或嵌套超过2层。应用不会自动执行或解压这些内容到用户目录。

任务停留在“排队中”：确认没有其他运行任务，并查看服务日志。V3 当前全局串行执行。

任务报 `unsafe_output` 或 `unsupported_output_type`：Agent 在交换目录中生成了链接、
子目录、可执行/脚本或不允许的扩展名。不要放宽为任意文件；应让任务重新生成允许类型。

任务报 `output_import_failed`：检查交换目录 ACL，但不要显示文件内容：

```bash
getfacl -p /data/openclaw/lan-chat/exchange
sudo journalctl -u lan-chat.service -n 100 --no-pager
```

预期至少包含 `user:lan-chat-admin:rwx`、`default:user:lan-chat:rwx` 和
`default:user:lan-chat-admin:rwx`。如果缺少 `default:user:lan-chat:rwx`，OpenClaw 创建的输出
可能对导入服务不可读；使用以下精确修复，不要放宽正式数据目录：

```bash
sudo setfacl -d -m u::rwx,u:lan-chat:rwx,u:lan-chat-admin:rwx,g::rwx,m::rwx,o::--- \
  /data/openclaw/lan-chat/exchange
```

数据目录仍只允许 `lan-chat` 访问。

## 升级与回滚

升级前先创建数据库备份，然后把新二进制安装为临时文件，停止服务后原子替换。
保留上一版二进制用于回滚。前端已嵌入二进制，服务器无需 Node/npm。

## 卸载

卸载会删除服务定义，但数据目录是否删除必须单独确认：

```bash
sudo systemctl disable --now lan-chat.service
sudo rm /etc/systemd/system/lan-chat.service
sudo systemctl daemon-reload
```

建议先保留 `/data/openclaw/lan-chat/data` 与 `backups`。确认备份有效后，才可另行删除
项目数据。卸载不修改 OpenClaw、不删除 `lan-assistant`、不修改现有标书 Agent。
