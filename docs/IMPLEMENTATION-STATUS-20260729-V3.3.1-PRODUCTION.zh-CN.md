# 智联 Agent V3.3.1 正式部署状态

更新时间：2026-07-29  
正式部署时间：2026-07-29 10:08:56  
状态：已部署并完成上线验收

## 1. 当前正式版本

```text
产品名称：智联 Agent
正式版本：V3.3.1
版本标识：3.3.1-20260729
访问地址：http://192.0.2.10:26010/
文档工具：http://192.0.2.10:26010/tools/pdf/
```

V3.3.0 已由 V3.3.1 替代，不再是当前正式版本。

## 2. 当前回滚点

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.3.1-YYYYMMDD-HHMMSS
```

该目录包含部署前 V3.3.0 二进制、原账号界面、SQLite schema v6 一致性备份、
部署前用户清单及校验文件。本次没有执行数据库迁移。

## 3. 正式服务器路径

```text
LAN Chat 二进制：
/data/openclaw/lan-chat/app/lan-chat

LAN Chat 数据库：
/data/openclaw/lan-chat/data/lan-chat.sqlite

账号管理界面：
/home/lan-chat-admin/lan-chat-account-ui.sh

V3.3.1 暂存目录：
/home/lan-chat-admin/lan-chat-v3.3.1-stage
```

账号界面打开命令：

```bash
sudo /home/lan-chat-admin/lan-chat-account-ui.sh
```

## 4. V3.3.1 正式功能

- 账号管理界面提供“新建用户、修改用户、用户列表”主菜单；
- 修改用户只要求原账号，不要求原密码；
- 可以修改用户名和密码，新用户名留空时保留原用户名；
- 修改保持原 `user_id`、部门、对话、消息、任务、附件和文件归属；
- 修改成功后撤销该用户全部旧登录会话；
- 重复用户名或其他更新失败时整笔事务回滚；
- 用户列表显示账号、部门、启停状态和创建时间，不显示密码哈希或内部用户 ID；
- 数据库 schema 继续为 v6，无迁移。

## 5. 上线验收结果

- `lan-chat.service`：active、running、result success、NRestarts 0；
- `pdf-toolbox-worker.service`：active；
- LAN Chat 二进制权限：`root:lan-chat 0750`；
- 账号管理界面权限：`root:root 0755`；
- 账号管理界面 SHA256：
  `8f41e9e19a74dd1ceee52077a245e07cefb650f4e7f971cdeb367e6fbb1d36aa`；
- `/api/health`：database ok、openclaw ok；
- `/api/public/tools/health`：ok；
- 未登录访问 `/api/conversations`：HTTP 401；
- Agent 登录页和文档工具页面均可访问；
- 部署脚本完成数据库检查和账号管理界面依赖检查；
- 部署时服务刚启动后的第一次健康探测曾返回连接失败，后续自动重试成功，
  未触发回滚。

## 6. 安全边界

- `lan-chat-admin` 不能读取正式二进制和数据库内容；
- 正式二进制只允许 root 和 `lan-chat` 组执行；
- 账号管理界面必须通过 sudo 运行，密码不进入命令参数或 shell 历史；
- 修改账号不会创建新用户或迁移目录，只原地更新稳定用户 ID；
- 公共知识库、标书知识库、Agent 路由和 OpenClaw 配置未被本次版本修改；
- 文档 Worker 的 Unix Socket、网络和文件访问隔离保持不变。
