# 智联 Agent V3.3.0 正式部署状态

更新时间：2026-07-28  
正式部署时间：2026-07-28 10:58:30  
状态：已部署并完成独立上线验收

## 1. 当前正式版本

```text
产品名称：智联 Agent
正式版本：V3.3.0
版本标识：3.3.0-20260728
访问地址：http://192.0.2.10:26010/
文档工具：http://192.0.2.10:26010/tools/pdf/
```

V3.2.2 已由 V3.3.0 替代，不再是当前正式版本。

## 2. 当前回滚点

本次部署前自动生成的正式回滚目录：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.3.0-YYYYMMDD-HHMMSS
```

该目录保存了部署前的 V3.2.2 二进制、`lan-chat.service`、环境文件以及相关校验信息。
数据库 schema 继续保持 v6，本次没有执行数据库迁移。

## 3. 服务器路径与服务

```text
LAN Chat 二进制：
/data/openclaw/lan-chat/app/lan-chat

LAN Chat 数据库：
/data/openclaw/lan-chat/data/lan-chat.sqlite

LAN Chat 环境文件：
/data/openclaw/lan-chat/secrets/lan-chat.env

文档 Worker：
/data/pdf-toolbox/worker/worker.py

Worker Unix Socket：
/run/pdf-toolbox/pdf-toolbox.sock

部署暂存目录：
/home/lan-chat-admin/lan-chat-v3.3.0-stage

systemd 服务：
lan-chat.service
pdf-toolbox-worker.service
```

外部只监听 `192.0.2.10:26010`。文档 Worker 不监听 TCP，未开放 `26020`。

## 4. 上线后验证结果

- `lan-chat.service`：active，结果 success，重启次数 0；
- `pdf-toolbox-worker.service`：active、enabled，结果 success，重启次数 0；
- Worker 使用独立用户 `pdf-toolbox` 和组 `pdf-toolbox-client`；
- `lan-chat` 服务账户已加入 `pdf-toolbox-client`；
- Worker 只允许 `AF_UNIX`，配置 `IPAddressDeny=any`；
- Worker `PrivateTmp=yes`、`ProtectSystem=strict`；
- RuntimeDirectory 为 `pdf-toolbox`，权限为 `0750`；
- 26020 没有 TCP 监听；
- 部署后 warning 及以上服务日志为空；
- `/api/health` 返回数据库与 OpenClaw 均为 ok；
- `/api/public/tools/health` 返回 ok；
- 未登录访问原 Agent API 仍返回 401；
- 缺少同源信息的公共转换请求返回 403；
- 已删除的网址转 Markdown API 返回 404；
- 使用 V3.3.0 更新说明完成一次真实文件转 Markdown，请求成功且结果包含 V3.3.0；
- 浏览器确认 Agent 登录页、无需登录文档工具入口及文档工具主界面正常；
- 浏览器确认“转 Markdown”仅提供本地文件上传，不提供网址输入。

## 5. 当前安全边界

- Agent 登录、会话、任务、附件和账户 API 继续受登录与 CSRF 保护；
- 只有固定文档转换接口无需登录，不允许任意命令或任意目标转发；
- 公共转换接口执行同源校验、专用请求头、文件大小、限流和并发限制；
- Worker 无 TCP、无互联网访问、无 RAG；
- Worker 不能访问 `/data/openclaw`，不能读取 Agent 工作区、数据库、公共知识库或标书知识库；
- 公共知识库与标书知识库的既有隔离关系未被本次部署修改；
- 账户、Agent、OpenClaw 配置和数据库内容未被本次功能部署修改。

## 6. 本地正式产物

```text
发布包：
release/lan-chat-tools-v3.3.0-linux-amd64-20260728.zip
SHA256：591bdda4e8924b447e7950ed717a7f3f1ea2002062a8984ab7e674b9419d831b

服务器暂存压缩包：
outputs/lan-chat-v3.3.0-stage-20260728.zip
SHA256：631f2246cdcaa96813ff1b5da6df427386ea3197d168acb0ac2185ff2ce2c9aa

Linux 二进制：
SHA256：3f9bea8f62473b10c45fadfa8d375323e9147eef1ad85edad280a435e466d818
```
