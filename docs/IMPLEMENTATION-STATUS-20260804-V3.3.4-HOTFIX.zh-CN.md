# V3.3.4 部门 Agent 路由热修复状态

日期：2026-08-04

## 现场证据

- 服务器 OpenClaw 版本为 `2026.6.11`，三个部门 Agent 均已注册。
- 未限定作用域的 HTTP 探针使用 `model: openclaw/lan-assistant` 和 `x-openclaw-agent-id: lan-assistant`，仍被保存为 `agent:main:*`。
- 使用 `agent:lan-assistant:<session-key>` 后，同一 Gateway 返回 HTTP 200，且会话保存为 `agent:lan-assistant:*`。
- 已安装的 OpenResponses 处理器解析了 Agent，但调用内部执行桥时未传入 `agentId`；内部执行桥随后把普通显式会话键限定到默认 Agent。

## 实现

- `internal/openclaw/client.go` 在 Gateway 边界添加规范 Agent 前缀。
- 数据库和 HTTP API 内部继续使用原逻辑会话键，避免数据迁移。
- 单元测试覆盖市场、技术和办公三个 Agent 的规范会话键。

## 发布范围

- 仅包含 V3.3.3 基础上的路由兼容热修复。
- V3.4.1 计划中的用户可编辑记忆功能不在本版本范围内。
