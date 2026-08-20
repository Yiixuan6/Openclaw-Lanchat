# 智联 Agent V3.3.0 候选版本实施状态

更新时间：2026-07-28  
状态：本地实施、构建与界面验收完成；服务器尚未修改

## 1. 正式版本与候选版本

当前服务器正式版本仍为：

```text
智联 Agent V3.2.2
版本标识：3.2.2-20260727
```

当前本地候选版本为：

```text
智联 Agent V3.3.0
版本标识：3.3.0-20260728
```

V3.2.2 的现有回滚点继续保留：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.2-YYYYMMDD-HHMMSS
```

本轮未连接服务器写入文件、未执行 sudo、未重启服务，也未修改数据库、账户、
Agent、知识库或 systemd。

## 2. 已实现功能

- 新增 `/tools/pdf/` 免登录文档工具入口。
- Agent 登录页和登录后侧栏均在新标签页打开文档工具。
- Agent 与文档工具继续共用 `192.0.2.10:26010`，不新增对外端口。
- 使用同一套 Svelte 5、TypeScript 6、Vite 8 前端工程和品牌组件。
- 保留浏览器端 PDF、图片和数字处理能力。
- 保留 DOC 转 DOCX、Word 转 PDF 和本地文件转 Markdown。
- 删除网址转 Markdown、Google Fonts、心跳和关闭服务接口。

## 3. 服务端边界

新增固定公开接口：

```text
GET  /api/public/tools/health
POST /api/public/tools/convert/doc-to-docx
POST /api/public/tools/convert/docx-to-pdf
POST /api/public/tools/convert/file-to-markdown
```

公开 POST 接口同时执行：

- 同源 `Origin` 校验；
- `X-Toolbox-Request: 1` 专用请求头；
- multipart 文件上传限定；
- 单请求 50 MiB 上限；
- 每 IP 每分钟 20 次；
- 全局最多两个转换并发；
- 五分钟网关超时；
- 100 MiB 输出上限。

原有对话、任务、附件和账户 API 继续执行登录与 CSRF 规则，未登录访问仍返回 401。

## 4. 隔离 worker

`pdf-toolbox-worker.service`：

- 使用独立 `pdf-toolbox` 无登录系统用户；
- 通过专用 `pdf-toolbox-client` 组只向 `lan-chat` 提供 Unix Socket；
- 只监听 `/run/pdf-toolbox/pdf-toolbox.sock`，不监听 TCP；
- 只允许 `AF_UNIX` 并设置 `IPAddressDeny=any`；
- systemd 明确设置 `InaccessiblePaths=/data/openclaw`；
- 不读取数据库、Agent 工作区、对话、任务、公共知识库或标书知识库；
- 使用 `PrivateTmp`，请求结束立即删除临时文件；
- 不使用 Flask、Gunicorn、pip、wheel 或第三方 Python 包；
- Office 使用服务器已有 LibreOffice，PDF 文本提取使用 `pdftotext`。

上传文件使用随机 UUID 磁盘名，并检查扩展名、PDF/OLE 文件头、Office ZIP 结构、
内部路径、条目数量、展开后大小和异常压缩比例。

## 5. 已完成验证

- Svelte 类型检查：0 个错误、0 个警告；
- Vite 双入口生产构建；
- 全量 Go 单元测试；
- Go vet；
- Go 模块校验；
- Linux amd64 静态二进制构建；
- Python worker 9 项单元测试与语法编译检查；
- 公开接口无会话成功、缺少同源或专用头拒绝、超大请求拒绝；
- 原有受保护 API 继续要求登录；
- Agent CSP 与文档工具 CSP 分路由隔离，未开启 `unsafe-eval`；
- 文档工具不再包含网址输入、互联网字体、心跳或关闭服务代码；
- 桌面布局与 390 × 844 手机布局浏览器检查；
- PDF、文档转换、图片处理、小工具和转 Markdown 分类切换；
- 本地计算器 `12+3=15`，不再使用动态代码执行；
- Agent 与文档工具同时保留在两个浏览器标签页。

## 6. 待服务器确认项目

服务器只读确认请求未通过本地授权通道，因此本轮没有重新确认：

```text
/usr/bin/pdftotext
```

部署脚本会在任何修改发生前检查 Python、LibreOffice、`pdftotext`、systemd、
现有服务、数据库和所有暂存文件 SHA256；任一条件不满足即直接退出。

## 7. 本地产物

Linux 二进制 SHA256：

```text
3f9bea8f62473b10c45fadfa8d375323e9147eef1ad85edad280a435e466d818
```

本地部署暂存目录：

```text
outputs/lan-chat-v3.3.0-stage
```

本地暂存压缩包：

```text
outputs/lan-chat-v3.3.0-stage-20260728.zip
SHA256：631f2246cdcaa96813ff1b5da6df427386ea3197d168acb0ac2185ff2ce2c9aa
```

建议服务器暂存路径：

```text
/home/lan-chat-admin/lan-chat-v3.3.0-stage
```

只有用户再次明确确认部署后，才允许把暂存文件传到服务器并执行：

```bash
sudo /home/lan-chat-admin/lan-chat-v3.3.0-stage/apply-lan-chat-v3.3.0-root.sh
```

部署脚本会先备份 V3.2.2 二进制、环境文件和 systemd 单元；失败时自动恢复
V3.2.2。数据库 schema 继续为 v6，不回滚、不迁移数据库。
