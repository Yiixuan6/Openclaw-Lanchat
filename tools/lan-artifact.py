#!/usr/bin/env python3
"""Generate bounded chart and office artifacts for LAN Chat agents.

This command intentionally accepts data, not source code. It only reads one
JSON specification from the current agent workspace and requires the
short-lived grant created for the current LAN Chat conversation turn.
"""

from __future__ import annotations

import json
import math
import os
import re
import stat
import sys
import time
import uuid
from pathlib import Path
from typing import Any


WORKSPACES = {
    Path("/data/openclaw/lan-chat/agent-workspace"),
    Path("/data/openclaw/lan-chat/agent-workspace-technology"),
    Path("/data/openclaw/lan-chat/agent-workspace-business"),
}
EXCHANGE_ROOT = Path("/data/openclaw/lan-chat/exchange")
GRANT_PATTERN = re.compile(r"^\.artifact-grant-[A-Za-z0-9_-]{43}\.json$")
CHAT_RUN_PATTERN = re.compile(r"^chat_[A-Za-z0-9_-]{1,128}$")
MAX_SPEC_BYTES = 512 * 1024
MAX_GRANT_BYTES = 4 * 1024
MAX_TEXT = 4_000
MAX_CHART_POINTS = 1_200
MAX_TABLE_CELLS = 50_000


class ArtifactError(ValueError):
    pass


def fail(message: str) -> None:
    print(f"lan-artifact: {message}", file=sys.stderr)
    raise SystemExit(2)


def clean_text(value: Any, field: str, limit: int = MAX_TEXT) -> str:
    if not isinstance(value, str):
        raise ArtifactError(f"{field} must be a string")
    value = value.strip()
    if len(value) > limit:
        raise ArtifactError(f"{field} is too long")
    return value


def clean_number(value: Any, field: str) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ArtifactError(f"{field} must be a number")
    result = float(value)
    if not math.isfinite(result) or abs(result) > 1e15:
        raise ArtifactError(f"{field} is outside the allowed range")
    return result


def require_regular_file(path: Path) -> None:
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise ArtifactError("specification must be a regular, unlinked file")


def load_spec(workspace: Path, argument: str) -> dict[str, Any]:
    candidate = Path(argument)
    if candidate.is_absolute():
        raise ArtifactError("specification path must be relative to the workspace")
    path = (workspace / candidate).resolve(strict=True)
    if path == workspace or workspace not in path.parents:
        raise ArtifactError("specification path escaped the workspace")
    require_regular_file(path)
    if path.stat().st_size > MAX_SPEC_BYTES:
        raise ArtifactError("specification is too large")
    with path.open("r", encoding="utf-8") as handle:
        value = json.load(handle)
    if not isinstance(value, dict):
        raise ArtifactError("specification root must be an object")
    return value


def expected_grant_owner_uid() -> int | None:
    if os.name != "posix":
        return None
    import pwd

    return pwd.getpwnam("lan-chat").pw_uid


def load_grant(argument: str) -> tuple[Path, Path]:
    candidate = Path(argument)
    if not candidate.is_absolute():
        raise ArtifactError("grant path must be absolute")
    absolute = Path(os.path.abspath(candidate))
    require_regular_file(absolute)
    path = absolute.resolve(strict=True)
    if path != absolute or not GRANT_PATTERN.fullmatch(path.name):
        raise ArtifactError("grant path is invalid")
    exchange_root = EXCHANGE_ROOT.resolve(strict=True)
    run_directory = path.parent
    if run_directory.parent != exchange_root or not CHAT_RUN_PATTERN.fullmatch(run_directory.name):
        raise ArtifactError("grant is outside a LAN Chat turn")
    if run_directory.resolve(strict=True) != run_directory:
        raise ArtifactError("chat turn directory must not be a symbolic link")
    grant_info = path.stat()
    owner_uid = expected_grant_owner_uid()
    if owner_uid is not None and grant_info.st_uid != owner_uid:
        raise ArtifactError("grant has an invalid owner")
    if os.name == "posix" and grant_info.st_mode & (stat.S_IWGRP | stat.S_IWOTH):
        raise ArtifactError("grant must not be group or world writable")
    if grant_info.st_size <= 0 or grant_info.st_size > MAX_GRANT_BYTES:
        raise ArtifactError("grant has an invalid size")
    with path.open("r", encoding="utf-8") as handle:
        value = json.load(handle)
    if not isinstance(value, dict) or value.get("version") != 1:
        raise ArtifactError("grant has an unsupported format")
    expires_at = value.get("expiresAtUnix")
    if isinstance(expires_at, bool) or not isinstance(expires_at, int):
        raise ArtifactError("grant expiry is invalid")
    now = int(time.time())
    if expires_at < now or expires_at > now + 2 * 60 * 60:
        raise ArtifactError("grant is expired or outside the allowed lifetime")
    directory = run_directory / "outputs"
    if value.get("outputsDirectory") != str(directory):
        raise ArtifactError("grant output directory does not match its turn")
    info = directory.lstat()
    if not stat.S_ISDIR(info.st_mode) or directory.resolve(strict=True) != directory:
        raise ArtifactError("grant output directory must be a real directory")
    return directory, path


def load_turn_grant(turn_reference: str) -> tuple[Path, Path]:
    if not CHAT_RUN_PATTERN.fullmatch(turn_reference):
        raise ArtifactError("turn reference is invalid")
    exchange_root = EXCHANGE_ROOT.resolve(strict=True)
    run_directory = exchange_root / turn_reference
    if run_directory.parent != exchange_root:
        raise ArtifactError("turn reference escaped the exchange root")
    info = run_directory.lstat()
    if not stat.S_ISDIR(info.st_mode) or run_directory.resolve(strict=True) != run_directory:
        raise ArtifactError("chat turn directory must be a real directory")
    grants = [entry for entry in run_directory.iterdir() if GRANT_PATTERN.fullmatch(entry.name)]
    if len(grants) != 1:
        raise ArtifactError("chat turn must contain exactly one grant")
    return load_grant(str(grants[0]))


def mark_grant(grant_path: Path, status_text: str, artifact: str = "") -> None:
    marker = Path(str(grant_path) + ".used")
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC
    if hasattr(os, "O_NOFOLLOW"):
        flags |= os.O_NOFOLLOW
    descriptor = os.open(marker, flags, 0o600)
    try:
        payload = json.dumps({"status": status_text, "artifact": artifact}, ensure_ascii=False).encode("utf-8")
        os.write(descriptor, payload)
    finally:
        os.close(descriptor)


def new_output(directory: Path, prefix: str, extension: str) -> Path:
    filename = f"{prefix}-{uuid.uuid4().hex[:12]}.{extension}"
    path = directory / filename
    if path.exists():
        raise ArtifactError("generated output path already exists")
    return path


def generate_chart(directory: Path, spec: dict[str, Any], allow_svg: bool) -> Path:
    chart_type = clean_text(spec.get("chart", "bar"), "chart", 20).lower()
    if chart_type not in {"bar", "line", "pie"}:
        raise ArtifactError("chart must be bar, line, or pie")
    output_format = clean_text(spec.get("format", "png"), "format", 10).lower()
    if output_format not in {"png", "svg"}:
        raise ArtifactError("format must be png or svg")
    if output_format == "svg" and not allow_svg:
        raise ArtifactError("LAN Chat conversation grants allow PNG charts only")

    import matplotlib

    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    labels_raw = spec.get("labels")
    series_raw = spec.get("series")
    if not isinstance(labels_raw, list) or not 1 <= len(labels_raw) <= 100:
        raise ArtifactError("labels must contain 1 to 100 items")
    if not isinstance(series_raw, list) or not 1 <= len(series_raw) <= 12:
        raise ArtifactError("series must contain 1 to 12 items")
    labels = [clean_text(value, f"labels[{index}]", 120) for index, value in enumerate(labels_raw)]
    series: list[tuple[str, list[float]]] = []
    total_points = 0
    for index, item in enumerate(series_raw):
        if not isinstance(item, dict):
            raise ArtifactError(f"series[{index}] must be an object")
        name = clean_text(item.get("name", f"Series {index + 1}"), f"series[{index}].name", 120)
        values_raw = item.get("values")
        if not isinstance(values_raw, list) or len(values_raw) != len(labels):
            raise ArtifactError(f"series[{index}].values length must match labels")
        values = [clean_number(value, f"series[{index}].values[{offset}]") for offset, value in enumerate(values_raw)]
        total_points += len(values)
        series.append((name, values))
    if total_points > MAX_CHART_POINTS:
        raise ArtifactError("chart contains too many points")
    if chart_type == "pie" and (len(series) != 1 or any(value < 0 for value in series[0][1])):
        raise ArtifactError("pie charts require one non-negative series")

    title = clean_text(spec.get("title", ""), "title", 240)
    x_label = clean_text(spec.get("xLabel", ""), "xLabel", 120)
    y_label = clean_text(spec.get("yLabel", ""), "yLabel", 120)
    plt.rcParams["font.sans-serif"] = ["Noto Sans CJK SC", "WenQuanYi Zen Hei", "DejaVu Sans"]
    plt.rcParams["axes.unicode_minus"] = False
    width = min(18.0, max(8.0, len(labels) * 0.55))
    figure, axis = plt.subplots(figsize=(width, 6.5), constrained_layout=True)

    if chart_type == "bar":
        group_width = 0.82
        bar_width = group_width / len(series)
        positions = list(range(len(labels)))
        for index, (name, values) in enumerate(series):
            offsets = [position - group_width / 2 + bar_width / 2 + index * bar_width for position in positions]
            axis.bar(offsets, values, width=bar_width, label=name)
        axis.set_xticks(positions, labels, rotation=35 if len(labels) > 8 else 0, ha="right" if len(labels) > 8 else "center")
    elif chart_type == "line":
        positions = list(range(len(labels)))
        for name, values in series:
            axis.plot(positions, values, marker="o", linewidth=2, label=name)
        axis.set_xticks(positions, labels, rotation=35 if len(labels) > 8 else 0, ha="right" if len(labels) > 8 else "center")
    else:
        axis.pie(series[0][1], labels=labels, autopct="%1.1f%%", startangle=90)
        axis.axis("equal")

    if chart_type != "pie":
        axis.grid(axis="y", alpha=0.22)
        if len(series) > 1 or series[0][0]:
            axis.legend()
        axis.set_xlabel(x_label)
        axis.set_ylabel(y_label)
    axis.set_title(title)
    output = new_output(directory, chart_type, output_format)
    figure.savefig(output, format=output_format, dpi=160)
    plt.close(figure)
    return output


def clean_rows(value: Any, field: str) -> list[list[Any]]:
    if not isinstance(value, list):
        raise ArtifactError(f"{field} must be an array")
    rows: list[list[Any]] = []
    cells = 0
    for row_index, raw_row in enumerate(value):
        if not isinstance(raw_row, list) or len(raw_row) > 100:
            raise ArtifactError(f"{field}[{row_index}] must be an array with at most 100 cells")
        row: list[Any] = []
        for column_index, cell in enumerate(raw_row):
            cells += 1
            if cells > MAX_TABLE_CELLS:
                raise ArtifactError("document contains too many cells")
            if cell is None or isinstance(cell, bool):
                row.append(cell)
            elif isinstance(cell, (int, float)):
                row.append(clean_number(cell, f"{field}[{row_index}][{column_index}]"))
            elif isinstance(cell, str):
                row.append(clean_text(cell, f"{field}[{row_index}][{column_index}]"))
            else:
                raise ArtifactError(f"{field}[{row_index}][{column_index}] has an unsupported value")
        rows.append(row)
    return rows


def generate_xlsx(directory: Path, spec: dict[str, Any]) -> Path:
    from openpyxl import Workbook
    from openpyxl.styles import Font

    sheets_raw = spec.get("sheets")
    if not isinstance(sheets_raw, list) or not 1 <= len(sheets_raw) <= 10:
        raise ArtifactError("sheets must contain 1 to 10 items")
    workbook = Workbook()
    workbook.remove(workbook.active)
    for index, item in enumerate(sheets_raw):
        if not isinstance(item, dict):
            raise ArtifactError(f"sheets[{index}] must be an object")
        title = clean_text(item.get("name", f"Sheet{index + 1}"), f"sheets[{index}].name", 31)
        if any(character in title for character in "[]:*?/\\"):
            raise ArtifactError(f"sheets[{index}].name contains an invalid character")
        rows = clean_rows(item.get("rows", []), f"sheets[{index}].rows")
        sheet = workbook.create_sheet(title=title)
        for row in rows:
            sheet.append(row)
        if rows:
            for cell in sheet[1]:
                cell.font = Font(bold=True)
            sheet.freeze_panes = "A2"
        for column in sheet.columns:
            width = min(50, max(10, max((len(str(cell.value or "")) for cell in column), default=0) + 2))
            sheet.column_dimensions[column[0].column_letter].width = width
    output = new_output(directory, "workbook", "xlsx")
    workbook.save(output)
    return output


def generate_docx(directory: Path, spec: dict[str, Any]) -> Path:
    from docx import Document

    title = clean_text(spec.get("title", ""), "title", 240)
    paragraphs_raw = spec.get("paragraphs", [])
    if not isinstance(paragraphs_raw, list) or len(paragraphs_raw) > 500:
        raise ArtifactError("paragraphs must contain at most 500 items")
    paragraphs = [clean_text(value, f"paragraphs[{index}]") for index, value in enumerate(paragraphs_raw)]
    tables_raw = spec.get("tables", [])
    if not isinstance(tables_raw, list) or len(tables_raw) > 20:
        raise ArtifactError("tables must contain at most 20 items")

    document = Document()
    if title:
        document.add_heading(title, level=0)
    for paragraph in paragraphs:
        document.add_paragraph(paragraph)
    for table_index, table_raw in enumerate(tables_raw):
        rows = clean_rows(table_raw, f"tables[{table_index}]")
        if not rows:
            continue
        column_count = max(len(row) for row in rows)
        table = document.add_table(rows=len(rows), cols=column_count)
        table.style = "Table Grid"
        for row_index, row in enumerate(rows):
            for column_index, cell in enumerate(row):
                table.cell(row_index, column_index).text = "" if cell is None else str(cell)
    output = new_output(directory, "document", "docx")
    document.save(output)
    return output


def generate_text(directory: Path, spec: dict[str, Any]) -> Path:
    output_format = clean_text(spec.get("format", "txt"), "format", 10).lower()
    if output_format not in {"txt", "md", "csv", "json"}:
        raise ArtifactError("text format must be txt, md, csv, or json")
    content = clean_text(spec.get("content", ""), "content", 256 * 1024)
    if output_format == "json":
        try:
            json.loads(content)
        except json.JSONDecodeError as error:
            raise ArtifactError("JSON text content is invalid") from error
    output = new_output(directory, "text", output_format)
    output.write_text(content, encoding="utf-8", newline="\n")
    return output


def parse_invocation(argv: list[str]) -> tuple[str, str]:
    if len(argv) != 3 or not CHAT_RUN_PATTERN.fullmatch(argv[2]):
        raise ArtifactError(
            "usage: lan-artifact SPEC.json chat_TURN_REFERENCE "
            "(the trusted turn reference from the current LAN Chat turn is required)"
        )
    return argv[1], argv[2]


def main() -> None:
    try:
        spec_argument, turn_reference = parse_invocation(sys.argv)
        workspace = Path.cwd().resolve(strict=True)
        if workspace not in WORKSPACES:
            raise ArtifactError("command must run from an approved LAN Agent workspace")
        spec = load_spec(workspace, spec_argument)
        directory, grant_path = load_turn_grant(turn_reference)
        mark_grant(grant_path, "invoked")
        artifact_type = clean_text(spec.get("type", ""), "type", 20).lower()
        if artifact_type == "chart":
            output = generate_chart(directory, spec, allow_svg=False)
        elif artifact_type == "xlsx":
            output = generate_xlsx(directory, spec)
        elif artifact_type == "docx":
            output = generate_docx(directory, spec)
        elif artifact_type == "text":
            output = generate_text(directory, spec)
        else:
            raise ArtifactError("type must be chart, xlsx, docx, or text")
        mark_grant(grant_path, "created", output.name)
        print(f"ARTIFACT {output}")
    except (ArtifactError, json.JSONDecodeError, OSError) as error:
        fail(str(error))


if __name__ == "__main__":
    main()
