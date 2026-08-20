# 智联 Agent V3.2.2 实施状态

更新时间：2026-07-27 09:58 CST

本文件是当前现网交接状态。V3.2.0 的部门 Agent、账户路由、权限与知识库实施细节继续参见
`IMPLEMENTATION-STATUS-20260724.zh-CN.md`。

## 1. 当前正式版本

- 用户界面名称：`智联 Agent`
- 内部项目与服务名：`LAN Chat V3.2.2`
- 版本标识：`3.2.2-20260727`
- systemd 服务：`lan-chat.service`
- 部署完成时间：`2026-07-27 09:58 CST`
- 服务状态：部署脚本终检 `active`

V3.2.2 在 V3.2.1 基础上去掉图标左下角气泡尾巴，并放大登录页品牌文字。
以下项目均未修改：

- 数据库 schema（继续为 v6）；
- 账户、部门和历史数据；
- `lan-technology`、`lan-business`、`lan-assistant` 路由；
- Agent 模型、工具权限和控制关系；
- 公共知识库、标书知识库及其隔离规则；
- Gateway、服务监听和服务器安全策略。

## 2. 服务器路径

```text
正式二进制：/data/openclaw/lan-chat/app/lan-chat
数据库：    /data/openclaw/lan-chat/data/lan-chat.sqlite
环境文件：  /data/openclaw/lan-chat/secrets/lan-chat.env
服务：      /etc/systemd/system/lan-chat.service
暂存目录：  /home/lan-chat-admin/lan-chat-v3.2.2-stage
```

监听地址保持：

```text
192.0.2.10:26010
```

## 3. 构建与校验

Linux 二进制 SHA256：

```text
5cec9287f15155064d16c240b82693b24cc6d8946c206952b8c1cef8597c927d
```

发布包 SHA256：

```text
39bdb69440627e22d4b5814a38386e606f0e170e1dbcc1b9f322092180bbdb26
```

已通过：

- Svelte 类型检查：0 个错误、0 个警告；
- Vite 生产构建；
- 全量 Go 单元测试；
- Go vet；
- Go 模块校验；
- Linux amd64 静态二进制构建；
- 桌面与 390 × 844 手机宽度视觉检查。

## 4. 部署与回滚点

管理员已执行：

```bash
sudo /home/lan-chat-admin/lan-chat-v3.2.2-stage/apply-lan-chat-v3.2.2-root.sh
```

V3.2.2 回滚目录：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.2-YYYYMMDD-HHMMSS
```

该目录保存升级前的 V3.2.1 二进制及 SHA256 校验文件。因为本版本不迁移数据库，
回滚 V3.2.2 时只需恢复 V3.2.1 二进制，不应回滚 schema v6 数据库。

V3.2.1 回滚点继续保留在：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.1-YYYYMMDD-HHMMSS
```

V3.2.0 升级前的完整二进制与 schema v5 回滚点继续保留在：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.0-YYYYMMDD-HHMMSS
```

## 5. 部署脚本验收

管理员终端返回：

```text
数据库检查：ok
智联 Agent V3.2.2 部署完成。
回滚目录：/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.2-YYYYMMDD-HHMMSS
```

部署脚本只有在暂存二进制 SHA256、服务启动、健康接口、数据库检查、schema v6
和 systemd 活动状态全部通过后才会输出“部署完成”。开头一次 `curl: (7)` 是服务
重启后首次探测时端口尚未就绪，后续重试已经通过。

本轮额外的远程只读复核因本地授权通道中断而未在服务器执行；该失败发生在命令启动前，
没有改变服务器状态。

## 6. 安全边界

- 浏览器只访问 LAN Chat 服务，不直接访问 OpenClaw Gateway。
- Gateway 继续只允许本机 loopback 访问，令牌不进入浏览器和源码。
- 三个部门账户仍由服务器白名单固定路由，前端不能选择任意 Agent。
- 部门 Agent 不允许访问 `main`；`main` 的控制范围保持既定规则。
- 公共知识库与标书知识库继续隔离；制作标书时只使用标书知识库。
- V3.2.2 部署没有改变任何文件访问权限、systemd 限制或数据库内容。
