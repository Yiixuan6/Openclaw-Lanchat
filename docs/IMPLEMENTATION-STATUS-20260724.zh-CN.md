# LAN Chat 部门 Agent 实施状态

更新时间：2026-07-24  
目标版本：LAN Chat V3.2.0（`3.2.0-20260724`）

当前状态：已部署并生效。

## 1. 已实施并生效

### OpenClaw Agent

- 新建 `lan-technology`，中文名“技术Agent”，模型
  `deepseek/deepseek-v4-pro`。
- 新建 `lan-business`，中文名“办公Agent”，模型
  `deepseek/deepseek-v4-flash`。
- 保留 `lan-assistant` Agent ID，中文名改为“市场Agent”，模型
  `deepseek/deepseek-v4-flash`。
- `main` 的显式调度白名单为：
  `lan-technology`、`lan-business`、`lan-assistant`、`bid-director`。
- `main` 不能直接调用五个标书专家。
- 技术和市场仅可读取自身工作区，并可调用 `bid-director`。
- 办公仅可读取自身工作区，没有子 Agent 工具，`allowAgents` 为空。
- 三个部门 Agent 均关闭 RAG、关闭提升权限、拒绝命令执行，且
  `tools.fs.workspaceOnly=true`。
- 未安装任何沙箱组件，`sandbox.mode=off`。

### 公共知识库

正式路径：

```text
/data/openclaw/lan-chat/公共知识库/
├── 用户上传待入库/
├── 已入库资料/
├── 归档资料/
└── INDEX.md
```

三个部门工作区仅发布 `INDEX.md` 和 `已入库资料/` 的只读视图。待入库和归档
目录不发布给部门 Agent。发布命令：

```bash
/data/openclaw/lan-chat/公共知识库/发布公共知识库.sh
```

公共知识库不使用 RAG，并与
`/data/openclaw/bid-kb-workspace/知识库` 严格隔离。正式标书只使用当前标书
项目资料和正式标书知识库。

### 验收结果

- OpenClaw Gateway 配置校验通过，连接探测为 `ok`。
- `lan-technology` 实际响应 `TECH_OK`，运行模型为
  `deepseek-v4-pro`。
- `lan-business` 实际响应 `BUSINESS_OK`，运行模型为
  `deepseek-v4-flash`。
- 技术 Agent 成功读取自身公共知识库 `INDEX.md`。
- 技术 Agent 尝试读取 `main` 工作区时被工作区边界拒绝。
- 办公 Agent 实际工具列表只有 `read`。
- LAN Chat V3.2.0 于 2026-07-24 17:31:49 CST 启动，现网健康检查为
  `database=ok`、`openclaw=ok`。
- 现网页面已加载 V3.2.0 前端资源，并包含“技术Agent”“办公Agent”
  “市场Agent”三个部门名称。

OpenClaw 回滚目录：

```text
/home/lan-chat-admin/openclaw-change-backups/lan-chat-departments-YYYYMMDD-HHMMSS
```

## 2. LAN Chat V3.2.0 已部署

LAN Chat V3.2.0 已完成：

- 账户 `department` 字段；
- 技术、办公、市场三部门严格映射；
- 对话和任务创建时固定保存 `agent_id`；
- OpenClaw 客户端只允许三个部门 Agent ID；
- 登录后显示对应中文 Agent 名称；
- `user add --department`；
- `user set-department --department`，并撤销旧会话；
- schema v5 到 v6 迁移和旧数据默认市场的测试；
- 全量 Go 测试、Go vet、前端类型检查和生产构建。

构建产物：

```text
/home/lan-chat-admin/lan-chat-v3.2.0-stage/lan-chat
```

二进制 SHA256：

```text
cb86307f48a3885a60893d8b4be4ca652d2e4a3282e6ab84770ff4459db3763b
```

本地发布包 SHA256：

```text
730653d49cd36b357659c09a239ce2dc50fe4847b33505bcbbae1cd67fab0819
```

## 3. 部署与回滚结果

服务器管理员已执行：

```bash
sudo /home/lan-chat-admin/lan-chat-v3.2.0-stage/apply-lan-chat-v3.2.0-root.sh
```

脚本已完成：

1. 校验暂存二进制 SHA256；
2. 停止 LAN Chat；
3. 使用现网 V3.1.2 二进制创建 schema v5 一致性备份；
4. 保存 V3.1.2 二进制；
5. 安装 V3.2.0 并启动服务；
6. 等待健康检查并确认 schema v6；
7. 任一步失败时自动恢复 V3.1.2 二进制和 schema v5 数据库。

本次 LAN Chat 回滚目录：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.0-YYYYMMDD-HHMMSS
```

其中包含 V3.1.2 二进制、schema v5 一致性数据库备份、校验文件和部署后的健康
检查结果。目录为 root 专用权限，普通 `lan-chat-admin` 账户不能列出内容。

部署脚本已确认数据库检查通过且 schema version 为 6。独立复核确认服务为
`active`，主进程启动时间为 2026-07-24 17:31:49 CST，健康接口正常。

## 4. 账户操作

旧账户迁移后默认是市场部门。新账户必须显式指定部门：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user add \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite \
  --username USERNAME \
  --department technology
```

调整已有账户：

```bash
sudo -u lan-chat /data/openclaw/lan-chat/app/lan-chat user set-department \
  --db /data/openclaw/lan-chat/data/lan-chat.sqlite \
  --username USERNAME \
  --department business
```

部门变更会撤销旧登录会话。已有对话和任务保持原 Agent，新建记录使用新部门
Agent。
