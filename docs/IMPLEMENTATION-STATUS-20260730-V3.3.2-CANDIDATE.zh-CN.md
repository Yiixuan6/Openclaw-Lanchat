# 智联 Agent V3.3.2 本地候选状态

更新时间：2026-07-30  
状态：本地实现和验证中，未部署服务器

## 1. 当前正式版本与回滚点

当前服务器正式版本仍为 V3.3.1：

```text
产品名称：智联 Agent
正式版本：V3.3.1
版本标识：3.3.1-20260729
```

当前正式回滚点保持不变：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.3.1-YYYYMMDD-HHMMSS
```

V3.3.2 只在本地工程中制作。未经用户确认，不上传、不执行部署脚本、不修改正式数据库。

## 2. 正式服务器路径

```text
LAN Chat 二进制：
/data/openclaw/lan-chat/app/lan-chat

LAN Chat 数据库：
/data/openclaw/lan-chat/data/lan-chat.sqlite

用户文件存储根目录：
/data/openclaw/lan-chat/data

账号管理界面：
/home/lan-chat-admin/lan-chat-account-ui.sh

计划中的 V3.3.2 暂存目录：
/home/lan-chat-admin/lan-chat-v3.3.2-stage
```

## 3. V3.3.2 候选改动

- 用户管理界面增加“永久删除用户”。
- 删除前强制两次账号输入、最终确认和 SQLite 一致性备份。
- 删除时短暂停止 LAN Chat，避免新的登录、消息或任务在删除期间写入。
- 数据库通过外键级联删除该用户的会话、对话、消息、附件和任务相关记录。
- 文件系统只删除 `/data/openclaw/lan-chat/data/users/<用户ID>/`。
- 删除操作写入脱敏管理员审计记录；原账号数据库记录已删除，审计中的用户外键置空。
- 数据库 schema 保持 v6，无迁移。

## 4. 明确不变的边界

- 不新增公网能力，不要求服务器联网。
- 不新增网页注册或网页用户删除接口。
- 不修改部门路由：
  - 技术部门：`lan-technology`
  - 办公部门：`lan-business`
  - 市场部门：`lan-assistant`
- 不删除、不改名任何 Agent。
- 不修改部门 Agent 工作区、记忆或模型。
- 不修改公共知识库、标书知识库或标书制作流程。
- 不修改 OpenClaw Gateway、令牌或外部 OpenClaw 会话状态。
- `main` 与标书制作 5 个 Agent 的既有控制边界保持不变。
- 文档工具 worker 的 Unix Socket、网络和文件隔离保持不变。

## 5. 删除备份与恢复边界

终端界面每次删除前创建：

```text
/data/openclaw/lan-chat/backups/user-delete-<账号>-<YYYYMMDD-HHMMSS>/
├── lan-chat-schema-v6.sqlite
├── user-list-before-delete.txt
└── SHA256SUMS
```

目录权限为 root 专用 `0700`。该备份完整保存 LAN Chat 数据库，但不额外复制用户原始
附件和任务文件。因此如需对高价值账号执行删除，应另行保留完整数据目录离线备份。

SQLite 删除与文件目录清理无法组成同一个原子事务。如果数据库删除成功而文件清理失败，
命令会明确报错；此时不得重复操作，应保留现场并根据删除前备份人工恢复或清理。

## 6. 本地验证

2026-07-30 已通过：

- `go test -buildvcs=false ./...`
- `go vet -buildvcs=false ./...`
- `go mod verify`
- `npm run check`：0 errors，0 warnings
- `npm run build`
- Python worker 9 项单元测试与语法编译检查
- Linux amd64、`CGO_ENABLED=0` 静态构建
- 账号管理 Bash 脚本语法检查
- V3.3.2 部署脚本 Bash 语法检查

关键候选文件 SHA-256：

```text
lan-chat:
181cf4ab2049e6b2801a7d5302e5365e157a0abb6996ae394e995be258e4727a

lan-chat-account-ui.sh:
0e668b2467156cb27669fd47a2c318b3002da53a72850adf5859a786b63f625b
```

V3.3.2 上传暂存包：

```text
文件：outputs/lan-chat-v3.3.2-stage-20260730.zip
SHA-256：9a07f0bb64eb152a6cf11f41f52d58914ab7918e9737e87e9bddbbea78087af4
```

包内 `SHA256SUMS` 已使用 `sha256sum -c` 全部验证通过。服务器仍未修改。
