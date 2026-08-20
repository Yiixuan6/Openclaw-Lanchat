# 文档工具隔离 Worker

该进程只监听 Unix Socket，不监听 TCP 端口，也不读取 LAN Chat 数据库、OpenClaw
工作区或知识库。它提供三个内部接口：

- `.doc` 转 `.docx`
- Word 文档转 PDF
- 本地文件转 Markdown

Markdown 转换支持 PDF、Office 文档、纯文本、Markdown、HTML、XML、CSV 和 JSON。
Office 转换使用服务器已有的 LibreOffice，PDF 文本提取使用 `pdftotext`。Worker
只使用 Python 标准库，不需要联网安装 Python 包。
