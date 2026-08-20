#!/usr/bin/env python3
"""Offline document conversion worker for LAN Chat.

The worker listens only on a Unix domain socket. It has no URL conversion
route, no static file route, and no dependency on OpenClaw or LAN Chat data.
"""

from __future__ import annotations

import argparse
import csv
import html
import io
import json
import mimetypes
import os
from pathlib import Path
import re
import shutil
import signal
import socketserver
import stat
import subprocess
import tempfile
import threading
import time
import zipfile
from email import policy
from email.parser import BytesParser
from html.parser import HTMLParser
from http.server import BaseHTTPRequestHandler
from urllib.parse import quote
from uuid import uuid4


MAX_REQUEST_BYTES = 50 * 1024 * 1024
MAX_OUTPUT_BYTES = 100 * 1024 * 1024
DEFAULT_SOCKET = "/run/pdf-toolbox/pdf-toolbox.sock"
DEFAULT_SOFFICE = "/usr/bin/soffice"
DEFAULT_PDFTOTEXT = "/usr/bin/pdftotext"

MARKDOWN_EXTENSIONS = {
    ".txt",
    ".md",
    ".markdown",
    ".csv",
    ".json",
    ".html",
    ".htm",
    ".xml",
    ".pdf",
    ".doc",
    ".docx",
    ".odt",
    ".rtf",
    ".xls",
    ".xlsx",
    ".ods",
    ".ppt",
    ".pptx",
    ".odp",
}
OFFICE_EXTENSIONS = {
    ".doc",
    ".docx",
    ".odt",
    ".rtf",
    ".xls",
    ".xlsx",
    ".ods",
    ".ppt",
    ".pptx",
    ".odp",
}
DOCUMENT_EXTENSIONS = {".doc", ".docx", ".odt", ".rtf"}
OLE_EXTENSIONS = {".doc", ".xls", ".ppt"}
ZIP_OFFICE_MARKERS = {
    ".docx": "word/document.xml",
    ".xlsx": "xl/workbook.xml",
    ".pptx": "ppt/presentation.xml",
    ".odt": "content.xml",
    ".ods": "content.xml",
    ".odp": "content.xml",
}
MAX_ZIP_ENTRIES = 2000
MAX_ZIP_EXPANDED_BYTES = 200 * 1024 * 1024


class ConversionError(Exception):
    def __init__(self, message: str, status: int = 400):
        super().__init__(message)
        self.status = status


class MarkdownHTMLParser(HTMLParser):
    """Small offline HTML-to-Markdown converter for local document output."""

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.parts: list[str] = []
        self.skip_depth = 0
        self.list_depth = 0
        self.link_targets: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        tag = tag.lower()
        if tag in {"script", "style", "noscript"}:
            self.skip_depth += 1
            return
        if self.skip_depth:
            return
        if re.fullmatch(r"h[1-6]", tag):
            self._block()
            self.parts.append("#" * int(tag[1]) + " ")
        elif tag in {"p", "div", "section", "article", "header", "footer", "table", "tr"}:
            self._block()
        elif tag == "br":
            self.parts.append("\n")
        elif tag in {"ul", "ol"}:
            self.list_depth += 1
            self._block()
        elif tag == "li":
            self._block()
            self.parts.append("  " * max(0, self.list_depth - 1) + "- ")
        elif tag in {"strong", "b"}:
            self.parts.append("**")
        elif tag in {"em", "i"}:
            self.parts.append("*")
        elif tag == "code":
            self.parts.append("`")
        elif tag in {"td", "th"}:
            if self.parts and not self.parts[-1].endswith(("\n", "| ")):
                self.parts.append(" | ")
        elif tag == "a":
            href = dict(attrs).get("href") or ""
            self.parts.append("[")
            self.link_targets.append(href)

    def handle_endtag(self, tag: str) -> None:
        tag = tag.lower()
        if tag in {"script", "style", "noscript"}:
            self.skip_depth = max(0, self.skip_depth - 1)
            return
        if self.skip_depth:
            return
        if re.fullmatch(r"h[1-6]", tag) or tag in {
            "p",
            "div",
            "section",
            "article",
            "header",
            "footer",
            "tr",
        }:
            self._block()
        elif tag in {"ul", "ol"}:
            self.list_depth = max(0, self.list_depth - 1)
            self._block()
        elif tag in {"strong", "b"}:
            self.parts.append("**")
        elif tag in {"em", "i"}:
            self.parts.append("*")
        elif tag == "code":
            self.parts.append("`")
        elif tag == "a":
            href = self.link_targets.pop() if self.link_targets else ""
            self.parts.append(f"]({href})" if href else "]")

    def handle_data(self, data: str) -> None:
        if not self.skip_depth:
            self.parts.append(data)

    def markdown(self) -> str:
        text = html.unescape("".join(self.parts)).replace("\r\n", "\n")
        text = re.sub(r"[ \t]+\n", "\n", text)
        text = re.sub(r"\n[ \t]+", "\n", text)
        text = re.sub(r"\n{3,}", "\n\n", text)
        return text.strip()

    def _block(self) -> None:
        if not self.parts:
            return
        current = "".join(self.parts[-2:])
        if current.endswith("\n\n"):
            return
        if current.endswith("\n"):
            self.parts.append("\n")
        else:
            self.parts.append("\n\n")


def log_event(event: str, **fields: object) -> None:
    record = {"event": event, "time": int(time.time()), **fields}
    print(json.dumps(record, ensure_ascii=False, separators=(",", ":")), flush=True)


def safe_filename(value: str) -> str:
    name = value.replace("\\", "/").rsplit("/", 1)[-1].strip()
    name = re.sub(r"[\x00-\x1f\x7f]", "", name)
    if not name or name in {".", ".."}:
        raise ConversionError("文件名无效")
    if len(name) > 180:
        suffix = Path(name).suffix[:20]
        name = name[: 180 - len(suffix)] + suffix
    return name


def decode_text(data: bytes) -> str:
    if data.startswith(b"\xef\xbb\xbf"):
        return data.decode("utf-8-sig")
    for encoding in ("utf-8", "gb18030", "big5"):
        try:
            return data.decode(encoding)
        except UnicodeDecodeError:
            continue
    return data.decode("utf-8", errors="replace")


def validate_file_signature(source: Path, suffix: str) -> None:
    with source.open("rb") as stream:
        header = stream.read(8192)
    if suffix == ".pdf":
        if not header.startswith(b"%PDF-"):
            raise ConversionError("文件内容与 PDF 扩展名不一致")
        return
    if suffix in OLE_EXTENSIONS:
        if not header.startswith(b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"):
            raise ConversionError("文件内容与旧版 Office 扩展名不一致")
        return
    if suffix == ".rtf":
        if not header.lstrip().startswith(b"{\\rtf"):
            raise ConversionError("文件内容与 RTF 扩展名不一致")
        return
    if suffix in ZIP_OFFICE_MARKERS:
        try:
            with zipfile.ZipFile(source) as archive:
                entries = archive.infolist()
                if len(entries) > MAX_ZIP_ENTRIES:
                    raise ConversionError("Office 文件包含过多内部条目")
                total_size = 0
                names: set[str] = set()
                for entry in entries:
                    normalized = entry.filename.replace("\\", "/")
                    if (
                        normalized.startswith("/")
                        or re.match(r"^[A-Za-z]:", normalized)
                        or ".." in Path(normalized).parts
                    ):
                        raise ConversionError("Office 文件包含不安全的内部路径")
                    if entry.flag_bits & 0x1:
                        raise ConversionError("不支持加密的 Office 文件")
                    total_size += entry.file_size
                    if total_size > MAX_ZIP_EXPANDED_BYTES:
                        raise ConversionError("Office 文件解压后超过大小限制", 413)
                    if (
                        entry.file_size > 1024 * 1024
                        and entry.compress_size > 0
                        and entry.file_size / entry.compress_size > 1000
                    ):
                        raise ConversionError("Office 文件压缩比例异常")
                    names.add(normalized)
                if ZIP_OFFICE_MARKERS[suffix] not in names:
                    raise ConversionError("文件内容与 Office 扩展名不一致")
                if suffix in {".docx", ".xlsx", ".pptx"} and "[Content_Types].xml" not in names:
                    raise ConversionError("Office 文件结构不完整")
        except zipfile.BadZipFile as error:
            raise ConversionError("Office 文件结构无效") from error
        return
    if b"\x00" in header:
        raise ConversionError("文本文件包含不支持的二进制内容")


def csv_to_markdown(text: str) -> str:
    rows = list(csv.reader(io.StringIO(text)))
    if not rows:
        return ""
    width = max(len(row) for row in rows)
    normalized = [row + [""] * (width - len(row)) for row in rows]

    def markdown_row(row: list[str]) -> str:
        cells = [cell.replace("|", "\\|").replace("\n", "<br>") for cell in row]
        return "| " + " | ".join(cells) + " |"

    result = [markdown_row(normalized[0]), "| " + " | ".join(["---"] * width) + " |"]
    result.extend(markdown_row(row) for row in normalized[1:])
    return "\n".join(result)


def html_to_markdown(text: str) -> str:
    parser = MarkdownHTMLParser()
    parser.feed(text)
    parser.close()
    return parser.markdown()


def run_command(command: list[str], timeout: int, home: Path) -> None:
    environment = {
        "HOME": str(home),
        "LANG": os.environ.get("LANG", "C.UTF-8"),
        "LC_ALL": os.environ.get("LC_ALL", "C.UTF-8"),
        "PATH": "/usr/bin:/bin",
    }
    result = subprocess.run(
        command,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=timeout,
        check=False,
        env=environment,
    )
    if result.returncode != 0:
        raise ConversionError("文档转换失败", 500)


def libreoffice_convert(source: Path, output_format: str, work_dir: Path) -> Path:
    soffice = os.environ.get("PDF_TOOLBOX_SOFFICE", DEFAULT_SOFFICE)
    if not Path(soffice).is_file():
        raise ConversionError("LibreOffice 转换组件不可用", 503)
    profile = work_dir / f"lo-profile-{uuid4().hex}"
    profile.mkdir(mode=0o700)
    command = [
        soffice,
        "--headless",
        "--nologo",
        "--nodefault",
        "--nolockcheck",
        "--nofirststartwizard",
        f"-env:UserInstallation={profile.as_uri()}",
        "--convert-to",
        output_format,
        "--outdir",
        str(work_dir),
        str(source),
    ]
    run_command(command, timeout=120, home=work_dir)
    expected = work_dir / f"{source.stem}.{output_format.split(':', 1)[0]}"
    if expected.is_file():
        return expected
    candidates = [
        path
        for path in work_dir.glob(f"{source.stem}.*")
        if path.is_file() and path != source
    ]
    if len(candidates) != 1:
        raise ConversionError("未生成有效的转换结果", 500)
    return candidates[0]


def convert_office_to_markdown(source: Path, work_dir: Path) -> str:
    try:
        output = libreoffice_convert(source, "html", work_dir)
        return html_to_markdown(decode_text(output.read_bytes()))
    except ConversionError:
        output = libreoffice_convert(source, "txt:Text", work_dir)
        return decode_text(output.read_bytes()).strip()


def convert_pdf_to_markdown(source: Path, work_dir: Path) -> str:
    pdftotext = os.environ.get("PDF_TOOLBOX_PDFTOTEXT", DEFAULT_PDFTOTEXT)
    if not Path(pdftotext).is_file():
        raise ConversionError("PDF 文本提取组件不可用", 503)
    output = work_dir / f"{source.stem}.txt"
    run_command([pdftotext, "-layout", str(source), str(output)], timeout=120, home=work_dir)
    if not output.is_file():
        raise ConversionError("PDF 文本提取失败", 500)
    return decode_text(output.read_bytes()).strip()


def file_to_markdown(source: Path, original_name: str, work_dir: Path) -> dict[str, object]:
    suffix = source.suffix.lower()
    if suffix not in MARKDOWN_EXTENSIONS:
        raise ConversionError("该文件格式暂不支持转 Markdown", 415)
    if suffix in OFFICE_EXTENSIONS:
        markdown = convert_office_to_markdown(source, work_dir)
    elif suffix == ".pdf":
        markdown = convert_pdf_to_markdown(source, work_dir)
    elif suffix == ".csv":
        markdown = csv_to_markdown(decode_text(source.read_bytes()))
    elif suffix == ".json":
        parsed = json.loads(decode_text(source.read_bytes()))
        markdown = "```json\n" + json.dumps(parsed, ensure_ascii=False, indent=2) + "\n```"
    elif suffix in {".html", ".htm", ".xml"}:
        markdown = html_to_markdown(decode_text(source.read_bytes()))
    else:
        markdown = decode_text(source.read_bytes()).strip()
    encoded_size = len(markdown.encode("utf-8"))
    if encoded_size > MAX_OUTPUT_BYTES:
        raise ConversionError("转换结果超过大小限制", 413)
    return {
        "success": True,
        "markdown": markdown,
        "title": Path(original_name).stem,
        "source_type": suffix.lstrip(".").upper() or "UNKNOWN",
    }


def convert_uploaded_file(operation: str, filename: str, payload: bytes) -> tuple[bytes, str, str]:
    original_name = safe_filename(filename)
    suffix = Path(original_name).suffix.lower()
    with tempfile.TemporaryDirectory(prefix="pdf-toolbox-") as temporary:
        work_dir = Path(temporary)
        source = work_dir / f"{uuid4().hex}{suffix}"
        source.write_bytes(payload)
        source.chmod(0o600)

        if operation == "doc-to-docx":
            if suffix != ".doc":
                raise ConversionError("仅支持 .doc 文件")
            validate_file_signature(source, suffix)
            output = libreoffice_convert(source, "docx", work_dir)
            output_name = f"{Path(original_name).stem}.docx"
            content_type = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
            data = output.read_bytes()
        elif operation == "docx-to-pdf":
            if suffix not in DOCUMENT_EXTENSIONS:
                raise ConversionError("仅支持 Word 文档")
            validate_file_signature(source, suffix)
            output = libreoffice_convert(source, "pdf", work_dir)
            output_name = f"{Path(original_name).stem}.pdf"
            content_type = "application/pdf"
            data = output.read_bytes()
        elif operation == "file-to-markdown":
            if suffix not in MARKDOWN_EXTENSIONS:
                raise ConversionError("该文件格式暂不支持转 Markdown", 415)
            validate_file_signature(source, suffix)
            result = file_to_markdown(source, original_name, work_dir)
            data = json.dumps(result, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            output_name = ""
            content_type = "application/json; charset=utf-8"
        else:
            raise ConversionError("不支持的转换操作", 404)

        if len(data) > MAX_OUTPUT_BYTES:
            raise ConversionError("转换结果超过大小限制", 413)
        return data, content_type, output_name


def parse_multipart_file(content_type: str, body: bytes) -> tuple[str, bytes]:
    if not content_type.lower().startswith("multipart/form-data;"):
        raise ConversionError("必须使用文件上传格式", 415)
    synthetic = (
        f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8")
        + body
    )
    message = BytesParser(policy=policy.default).parsebytes(synthetic)
    files: list[tuple[str, bytes]] = []
    if not message.is_multipart():
        raise ConversionError("文件上传格式无效")
    for part in message.iter_parts():
        if part.get_content_disposition() != "form-data":
            continue
        if part.get_param("name", header="content-disposition") != "file":
            continue
        filename = part.get_filename()
        if filename:
            files.append((filename, part.get_payload(decode=True) or b""))
    if len(files) != 1:
        raise ConversionError("每次必须上传一个文件")
    filename, payload = files[0]
    if not payload:
        raise ConversionError("文件内容为空")
    if len(payload) > MAX_REQUEST_BYTES:
        raise ConversionError("文件超过 50 MiB", 413)
    return filename, payload


class WorkerHandler(BaseHTTPRequestHandler):
    server_version = "LANChatToolbox/1"
    sys_version = ""

    def do_GET(self) -> None:  # noqa: N802
        if self.path != "/health":
            self.send_json(404, {"status": "not_found"})
            return
        self.send_json(
            200,
            {
                "status": "ok",
                "libreoffice": Path(
                    os.environ.get("PDF_TOOLBOX_SOFFICE", DEFAULT_SOFFICE)
                ).is_file(),
                "pdftotext": Path(
                    os.environ.get("PDF_TOOLBOX_PDFTOTEXT", DEFAULT_PDFTOTEXT)
                ).is_file(),
            },
        )

    def do_POST(self) -> None:  # noqa: N802
        started = time.monotonic()
        operation = self.path.removeprefix("/convert/")
        if self.path not in {
            "/convert/doc-to-docx",
            "/convert/docx-to-pdf",
            "/convert/file-to-markdown",
        }:
            self.send_json(404, {"success": False, "error": "不支持的转换操作"})
            return
        if self.headers.get("X-LAN-Chat-Worker-Request") != "1":
            self.send_json(403, {"success": False, "error": "请求来源无效"})
            return
        try:
            if self.headers.get("Transfer-Encoding"):
                raise ConversionError("不支持分块上传")
            try:
                content_length = int(self.headers.get("Content-Length", ""))
            except ValueError as error:
                raise ConversionError("缺少有效的文件大小") from error
            if content_length <= 0:
                raise ConversionError("上传内容为空")
            if content_length > MAX_REQUEST_BYTES:
                raise ConversionError("上传内容超过 50 MiB", 413)
            body = self.rfile.read(content_length)
            if len(body) != content_length:
                raise ConversionError("上传内容不完整")
            filename, payload = parse_multipart_file(
                self.headers.get("Content-Type", ""), body
            )
            data, content_type, output_name = convert_uploaded_file(
                operation, filename, payload
            )
            headers = {"Content-Type": content_type, "Cache-Control": "no-store"}
            if output_name:
                headers["Content-Disposition"] = (
                    "attachment; filename*=UTF-8''" + quote(output_name, safe="")
                )
            self.send_bytes(200, data, headers)
            log_event(
                "conversion",
                operation=operation,
                status=200,
                input_bytes=len(payload),
                output_bytes=len(data),
                duration_ms=int((time.monotonic() - started) * 1000),
            )
        except ConversionError as error:
            self.send_json(error.status, {"success": False, "error": str(error)})
            log_event(
                "conversion",
                operation=operation,
                status=error.status,
                duration_ms=int((time.monotonic() - started) * 1000),
            )
        except (json.JSONDecodeError, csv.Error):
            self.send_json(400, {"success": False, "error": "文件内容格式无效"})
        except subprocess.TimeoutExpired:
            self.send_json(504, {"success": False, "error": "文档转换超时"})
        except Exception as error:  # The diagnostic stays in the local journal only.
            log_event("worker_error", operation=operation, error=type(error).__name__)
            self.send_json(500, {"success": False, "error": "文档转换失败"})

    def send_json(self, status_code: int, payload: dict[str, object]) -> None:
        data = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode(
            "utf-8"
        )
        self.send_bytes(
            status_code,
            data,
            {"Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store"},
        )

    def send_bytes(
        self, status_code: int, data: bytes, headers: dict[str, str]
    ) -> None:
        self.send_response(status_code)
        for name, value in headers.items():
            self.send_header(name, value)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, _format: str, *_args: object) -> None:
        return


if hasattr(socketserver, "UnixStreamServer"):

    class ThreadingUnixServer(  # type: ignore[misc]
        socketserver.ThreadingMixIn, socketserver.UnixStreamServer
    ):
        daemon_threads = True
        allow_reuse_address = False
        request_queue_size = 4

else:

    class ThreadingUnixServer:  # Windows import support for unit tests only.
        def __init__(self, *_args: object, **_kwargs: object) -> None:
            raise RuntimeError("Unix domain socket server is unavailable")


def prepare_socket(socket_path: Path) -> None:
    socket_path.parent.mkdir(mode=0o750, parents=True, exist_ok=True)
    if socket_path.exists() or socket_path.is_symlink():
        mode = socket_path.lstat().st_mode
        if not stat.S_ISSOCK(mode):
            raise RuntimeError(f"refusing to replace non-socket path: {socket_path}")
        socket_path.unlink()


def serve(socket_name: str) -> None:
    socket_path = Path(socket_name)
    prepare_socket(socket_path)
    server = ThreadingUnixServer(str(socket_path), WorkerHandler)
    socket_path.chmod(0o660)
    shutdown_started = threading.Event()

    def stop(_signum: int, _frame: object) -> None:
        if shutdown_started.is_set():
            return
        shutdown_started.set()
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    log_event("worker_started")
    try:
        server.serve_forever(poll_interval=0.25)
    finally:
        server.server_close()
        if socket_path.exists() and stat.S_ISSOCK(socket_path.lstat().st_mode):
            socket_path.unlink()
        log_event("worker_stopped")


def main() -> None:
    parser = argparse.ArgumentParser(description="LAN Chat offline document worker")
    parser.add_argument(
        "--socket",
        default=os.environ.get("PDF_TOOLBOX_SOCKET", DEFAULT_SOCKET),
        help="Unix domain socket path",
    )
    arguments = parser.parse_args()
    serve(arguments.socket)


if __name__ == "__main__":
    main()
