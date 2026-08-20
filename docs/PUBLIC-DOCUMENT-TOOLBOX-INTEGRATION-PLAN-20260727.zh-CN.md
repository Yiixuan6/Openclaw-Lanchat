# 智联 Agent 公共文档工具整合方案

方案日期：2026-07-27  
方案状态：本地实施与验证中，尚未部署服务器  
建议目标版本：智联 Agent V3.3.0

## 1. 方案结论

将现有 PDF 工具箱迁移到智联 Agent 的前端工程中，统一使用：

- Svelte 5；
- TypeScript 6；
- Vite 8；
- 本地打包的 PDF.js、jsPDF、JSZip 和字体资源。

智联 Agent 与文档工具使用同一个地址和同一个发布包，但保持两个独立入口：

```text
http://192.0.2.10:26010/
└── 智联 Agent，必须登录

http://192.0.2.10:26010/tools/pdf/
└── 公共文档工具，无需登录
```

文档工具默认在新浏览器标签页打开，因此用户可以同时使用 Agent 和文档处理功能。

## 2. 已确认的产品边界

### 2.1 保留

- PDF 添加文字或图片水印；
- PDF 分割；
- PDF 页面裁剪和白边检测；
- PDF 页面尺寸调整；
- PDF 添加页码；
- PDF 转图片；
- PDF 转 Word；
- DOC 转 DOCX；
- Word 转 PDF；
- 本地文件转 Markdown；
- Markdown 结果预览、复制和下载 `.md`；
- 图片拼接和裁剪；
- 数字转中文大写金额。

### 2.2 删除

- 网址转 Markdown；
- 所有 CDN、Google Fonts 和互联网资源；
- 浏览器心跳自动关闭服务；
- `/shutdown` HTTP 接口；
- Windows 自动打开浏览器和交互式端口选择；
- 对项目根目录任意文件的静态访问。

### 2.3 不包含

- 不开放公网；
- 不连接互联网；
- 不建立文档工具账户；
- 不保存使用历史；
- 不永久保存上传文件；
- 不调用任何 Agent；
- 不读取对话、任务、数据库、公共知识库或标书知识库；
- 不访问 `main` 或 OpenClaw Gateway。

## 3. 总体架构

```text
局域网浏览器
    │
    │ 192.0.2.10:26010
    ▼
LAN Chat Go 服务
    ├── /                         智联 Agent 登录入口
    ├── /api/*                    原有登录鉴权 API
    ├── /tools/pdf/               免登录文档工具前端
    └── /api/public/tools/*       免登录但严格受限的转换 API
                                      │
                                      │ Unix Socket
                                      ▼
                           pdf-toolbox-worker.service
                               ├── LibreOffice
                               ├── Python 标准库离线转换
                               ├── pdftotext
                               └── 临时文件目录
```

外部继续只开放现有端口 `192.0.2.10:26010`，不增加 `26020`，也不需要为文档工具
单独安装 Nginx。

## 4. 前端工程设计

### 4.1 一个工程、两个入口

Vite 使用多页面构建：

```text
web/index.html
└── 智联 Agent

web/tools/pdf/index.html
└── 公共文档工具
```

两个入口共享：

- 品牌图标；
- 颜色和排版变量；
- 按钮、卡片、提示和文件选择组件；
- 响应式断点；
- 错误提示和无障碍规则。

PDF.js、jsPDF、JSZip 等较大依赖只进入文档工具的独立代码块，不增加智联 Agent
登录页和对话页的初始加载体积。

### 4.2 智联 Agent 入口

登录页增加次要入口：

```text
登录智联 Agent
无需登录使用文档工具
```

“无需登录使用文档工具”使用新标签页打开 `/tools/pdf/`。

登录后的侧栏增加“文档工具”，同样默认在新标签页打开。这样正在进行的 Agent
对话、流式回复和任务页面不会被替换。

### 4.3 文档工具页面

顶部：

- 智联 Agent 品牌；
- “文档工具”分区名称；
- “无需登录”状态；
- “仅限局域网”状态；
- “返回登录”按钮。

左侧分类：

```text
PDF处理
文档转换
图片处理
小工具
```

“文档转换”包含：

```text
DOC → DOCX
Word → PDF
PDF → Word
文件 → Markdown
```

### 4.4 文件状态

- PDF 水印、分割、裁剪、页码和转图片优先在浏览器内存中处理；
- 切换文档工具内部功能时保留当前文件和处理参数；
- 离开或刷新文档工具页面时清除浏览器内存状态；
- 默认通过独立标签页使用，避免切换回 Agent 时丢失文件状态；
- 不把文档工具文件写入 LAN Chat 附件、对话或任务系统。

## 5. 后端接口

### 5.1 公开接口

仅增加固定白名单接口：

```text
GET  /api/public/tools/health
POST /api/public/tools/convert/doc-to-docx
POST /api/public/tools/convert/docx-to-pdf
POST /api/public/tools/convert/file-to-markdown
```

不提供：

```text
/api/public/tools/convert/url
/shutdown
任意路径读取
任意命令执行
任意文件下载
```

### 5.2 公开接口与原有 API 隔离

- `/api/*` 继续执行登录会话和 CSRF 检查；
- `/api/public/tools/*` 不读取登录会话；
- 公开路由使用独立 Go Handler 和独立测试；
- 公开路由不能调用 OpenClaw 客户端；
- 公开路由不能访问 LAN Chat store、任务执行器和知识库；
- 公开路由只能通过固定 Unix Socket 调用文档转换服务。

## 6. 文档转换服务

### 6.1 服务身份

建立独立系统账户：

```text
pdf-toolbox
```

要求：

- 无登录 shell；
- 不属于 `lan-chat-admin`、`lan-chat`、`officeadmin` 等高权限组；
- 不能读取 `/data/openclaw`；
- 不能读取用户主目录；
- 只能读取自身程序目录并写入临时目录。

### 6.2 路径

```text
/data/pdf-toolbox/worker
/run/pdf-toolbox/pdf-toolbox.sock
```

临时文件使用 systemd `PrivateTmp`，不建立持久上传目录、历史目录或 Python venv。

### 6.3 网络

- 不监听 TCP；
- 只监听 `/run/pdf-toolbox/pdf-toolbox.sock`；
- systemd 只允许 `AF_UNIX`，并设置 `IPAddressDeny=any`；
- 不能访问互联网；
- 不能访问局域网；
- 不能访问 `127.0.0.1:18789`；
- 不能访问 `192.0.2.10:26010`；
- 不使用 DNS。

### 6.4 systemd 限制

建议：

```text
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictAddressFamilies=AF_UNIX
IPAddressDeny=any
InaccessiblePaths=/data/openclaw
MemoryMax=768M
CPUQuota=200%
TasksMax=128
```

只放行：

```text
ReadWritePaths=/run/pdf-toolbox
RuntimeDirectory=pdf-toolbox
```

## 7. 文件安全

### 7.1 上传限制

- 单文件最大 50 MiB；
- 同一请求只允许一个服务端转换文件；
- 服务器最多同时执行两个转换；
- Go 网关最长五分钟，单次 LibreOffice 或 PDF 提取最长 120 秒；
- 输出大小设上限；
- 不接受空文件；
- 不接受符号链接和目录；
- 不使用客户端文件名作为磁盘路径；
- 内部统一使用随机 UUID 文件名。

### 7.2 格式验证

同时检查：

- 扩展名；
- 文件头；
- ZIP 容器内部结构；
- 解压后文件数量和总体积。

浏览器提供的 MIME 只作界面提示，不作为安全判断依据。

第一版允许：

```text
DOC、DOCX、PDF、PPTX、XLSX
TXT、MD、HTML、CSV、JSON、XML
```

第一版拒绝：

```text
ZIP、RAR、7Z
EXE、DLL、BAT、CMD、PS1、SH
带宏 Office 文件
类型伪装文件
```

### 7.3 临时文件

- 每次请求建立独立 `0700` 临时目录；
- 文件权限为 `0600`；
- LibreOffice 每次使用独立用户配置目录；
- 请求完成后立即删除；
- 服务启动时清理上次异常退出遗留的过期文件；
- 不提供历史记录和文件列表；
- 日志不记录文件内容、完整文件名或 Markdown 正文。

## 8. Markdown 转换

保留“文件转 Markdown”，但只接受本地文件。

处理流程：

```text
浏览器选择文件
    ↓
Go 公开接口检查大小和请求来源
    ↓
Unix Socket
    ↓
Python 标准库按白名单转换
    ├── Office → LibreOffice → HTML/TXT → Markdown
    ├── PDF → pdftotext
    └── TXT/MD/HTML/CSV/JSON/XML → 本地解析
    ↓
返回 Markdown 文本
    ↓
浏览器预览、复制或下载 .md
```

worker 不使用第三方 Python 包，不需要 wheel、pip 或服务器联网安装依赖。

彻底删除网址输入框及 URL 转换接口，确保不会形成 SSRF，也不需要给转换服务任何网络权限。

## 9. 免登录模式的限制与保护

文档工具没有用户身份，因此：

- 无法按人员审计；
- 无法按账号保存历史；
- 无法恢复关闭页面前的文件；
- 任何位于允许局域网网段内的设备都可以使用。

补偿措施：

- 服务器继续只绑定 `192.0.2.10`；
- UFW 只允许确认后的办公局域网网段访问 `26010`；
- 不启用 CORS；
- 公开 POST 接口检查同源 `Origin`；
- 要求文档工具前端添加固定自定义请求头；
- 按来源 IP 限速；
- 每个 IP 限制排队数量；
- 全局只允许两个转换任务；
- 超限返回 `429`，不影响 Agent 服务。

## 10. Content Security Policy

智联 Agent 原有页面继续使用当前严格 CSP，不因文档工具降低安全级别。

文档工具单独设置：

```text
default-src 'self'
script-src 'self'
style-src 'self'
font-src 'self'
connect-src 'self'
worker-src 'self' blob:
img-src 'self' data: blob:
object-src 'none'
frame-ancestors 'none'
base-uri 'none'
form-action 'self'
```

页面不加载 Google Fonts、CDN、远程图片、远程脚本或外部样式。

## 11. 资源评估

服务器现状：

- 4 核 CPU；
- 7.2 GiB 内存；
- 可用内存约 5.1 GiB；
- `/data` 可用约 434 GiB；
- Python 3.14.4；
- LibreOffice 26.2.4.2；
- AppArmor 和 UFW 已启用。

结论：

- 浏览器侧 PDF 操作基本不占服务器 CPU；
- 两个并发 LibreOffice 或本地文本转换在当前资源下可行；
- 文档 worker 限制 768 MiB 内存后不会明显挤占 OpenClaw 和 LAN Chat；
- 不需要 Docker、Podman 或新增对外端口。

## 12. 开发阶段

### 阶段一：公共前端

- 建立 Vite 第二入口；
- 建立 Svelte 品牌外壳和旧工具兼容适配层；
- 先保持现有处理算法稳定，后续按模块逐步改为 Svelte 状态；
- 迁移现有 PDF 和图片处理算法；
- 本地化字体和依赖；
- 增加登录页和侧栏的新标签页入口。

### 阶段二：转换 worker

- 删除心跳、自动退出和 `/shutdown`；
- 删除 URL 转换；
- 限制静态和 API 路由；
- 修复客户端文件名路径问题；
- 增加格式、大小、超时和并发限制；
- 只使用 Python 标准库，避免服务器安装 Python 依赖；
- 建立 Unix Socket 服务模式。

### 阶段三：Go 公共网关

- 增加固定公开 API；
- 加入同源、限速、上传和并发检查；
- 通过 Unix Socket 流式转发；
- 保持原有登录 API 完全不变；
- 增加安全响应头和分路由 CSP。

### 阶段四：测试

- Svelte 类型检查和生产构建；
- Go 单元测试、集成测试、vet；
- Python worker 单元测试；
- 文档格式、恶意文件名、超大文件和伪装文件测试；
- 两个标签页同时使用测试；
- 手机和平板布局测试；
- 断网环境测试；
- Worker 不能访问 OpenClaw、LAN Chat 数据和局域网的隔离测试。

## 13. 部署顺序

建议按 V3.3.0 发布：

1. 备份现网 V3.2.2 二进制和配置；
2. 服务器暂存 worker 和新 LAN Chat 二进制；
3. 校验全部 SHA256；
4. 创建独立账户、目录、Unix Socket 和 systemd 服务；
5. 先启动 worker，只做本机 Unix Socket 验收；
6. 部署新的 LAN Chat 二进制；
7. 验证原有登录、三个部门 Agent、对话和任务；
8. 验证免登录 `/tools/pdf/`；
9. 验证文件转 Markdown 和 LibreOffice 转换；
10. 验证同时打开 Agent 与文档工具；
11. 验证无新增监听端口和无外联能力。

## 14. 回滚方案

因为不修改 LAN Chat 数据库 schema，回滚不需要恢复数据库。

回滚步骤：

1. 恢复 V3.2.2 LAN Chat 二进制；
2. 重启 `lan-chat.service`；
3. 停止并禁用 `pdf-toolbox-worker.service`；
4. 保留 worker 暂存包和日志用于分析；
5. 确认 systemd 私有临时目录已随服务停止清理；
6. 验证登录、对话、任务和三个部门 Agent。

V3.2.2 现有回滚点继续保留，不覆盖：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.2.2-YYYYMMDD-HHMMSS
```

## 15. 验收标准

满足以下全部条件才允许正式启用：

- 未登录访问 `/tools/pdf/` 成功；
- 未登录访问原有对话、任务和用户 API 仍返回 401；
- 文档工具与 Agent 可以在两个标签页同时工作；
- PDF 浏览器侧处理不上传服务器；
- 文件转 Markdown 可预览、复制和下载；
- URL 转换入口和接口不存在；
- 关闭工具页后临时文件被删除；
- 文档 worker 无 TCP 监听；
- 文档 worker 无互联网和局域网访问能力；
- 文档 worker 无法读取 LAN Chat 数据库、工作区和知识库；
- 大文件、恶意文件和高频请求被正确拒绝；
- 原有 LAN Chat 健康检查、账号隔离和 Agent 路由全部通过；
- 服务器只保留现有对外业务端口 `26010`。

## 16. 最终推荐

采用“一套前端工程、两个入口、一个对外端口、一个隔离 worker”的方案：

- 智联 Agent 保持登录；
- 文档工具免登录；
- 默认新标签页打开；
- 同时使用互不影响；
- 文件转 Markdown 保留；
- URL 转 Markdown 删除；
- 所有资源本地化；
- 转换服务完全断网；
- 不改变 Agent、模型、权限和知识库边界。

本方案只定义实施路径，当前未修改源码、数据库、服务器配置或运行服务。
