#!/usr/bin/env bash
set -euo pipefail

app_url="${LAN_CHAT_VERIFY_URL:-http://192.0.2.10:26010}"
database="${LAN_CHAT_DB_PATH:-/data/openclaw/lan-chat/data/lan-chat.sqlite}"
binary="/data/openclaw/lan-chat/app/lan-chat"
environment_file="/data/openclaw/lan-chat/secrets/lan-chat.env"
storage_root="/data/openclaw/lan-chat/data"
exchange_root="${LAN_CHAT_TASK_EXCHANGE_ROOT:-/data/openclaw/lan-chat/exchange}"

echo "[1/10] systemd 服务"
systemctl is-active --quiet lan-chat.service
systemctl is-enabled --quiet lan-chat.service

echo "[2/10] 应用健康检查"
curl --fail --silent --show-error --max-time 8 "${app_url}/api/health"
echo

echo "[3/10] 应用监听端口"
ss -ltnH '( sport = :26010 )'

echo "[4/10] Gateway 仅监听 loopback"
gateway_sockets="$(ss -ltnH '( sport = :18789 )')"
test -n "$gateway_sockets"
if echo "$gateway_sockets" | awk '{print $4}' | grep -Ev '^(127\.0\.0\.1|\[::1\]):18789$' >/dev/null; then
    echo "失败：发现非 loopback Gateway 监听地址" >&2
    exit 1
fi

echo "[5/10] 敏感文件权限"
test "$(stat -c '%a' "$environment_file")" = "600"
test "$(stat -c '%U' "$environment_file")" = "root"

echo "[6/10] 数据库一致性与 schema v7"
sudo -u lan-chat "$binary" db check --db "$database"
python3 - "$database" <<'PY'
import sqlite3
import sys

connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
version = connection.execute("PRAGMA user_version").fetchone()[0]
tables = {row[0] for row in connection.execute("SELECT name FROM sqlite_master WHERE type='table'")}
required = {"users", "conversations", "tasks", "task_inputs", "task_outputs", "task_attempts", "user_memories"}
columns = {
    "users": {row[1] for row in connection.execute("PRAGMA table_info(users)")},
    "conversations": {row[1] for row in connection.execute("PRAGMA table_info(conversations)")},
    "tasks": {row[1] for row in connection.execute("PRAGMA table_info(tasks)")},
}
missing_columns = {
    "users": {"department", "nickname"} - columns["users"],
    "conversations": {"agent_id"} - columns["conversations"],
    "tasks": {"agent_id"} - columns["tasks"],
}
missing_columns = {table: sorted(values) for table, values in missing_columns.items() if values}
if version != 7 or not required.issubset(tables) or missing_columns:
    raise SystemExit(f"schema 验证失败：version={version}, missing={sorted(required - tables)}")
print({"schemaVersion": version, "tables": sorted(required), "missingColumns": missing_columns})
PY

echo "[7/10] 用户文件目录权限"
test "$(stat -c '%a' "$storage_root")" = "700"
test "$(stat -c '%U' "$storage_root")" = "lan-chat"
test "$(stat -c '%a' "$storage_root/.tmp")" = "700"
test "$(stat -c '%U' "$storage_root/.tmp")" = "lan-chat"
if test -d "$storage_root/users"; then
    if find "$storage_root/users" -type f ! -perm 0600 -print -quit | grep -q .; then
        echo "失败：发现权限不是 0600 的用户文件" >&2
        exit 1
    fi
    if find "$storage_root/users" -path '*/memory*' -type d ! -perm 0700 -print -quit | grep -q .; then
        echo "失败：发现权限不是 0700 的记忆目录" >&2
        exit 1
    fi
    if find "$storage_root/users" -path '*/memory*' -type l -print -quit | grep -q .; then
        echo "失败：记忆目录中发现符号链接" >&2
        exit 1
    fi
fi

echo "[8/10] 任务交换目录与 ACL"
command -v soffice >/dev/null
test -d "$exchange_root"
test "$(stat -c '%U' "$exchange_root")" = "lan-chat"
test "$(stat -c '%a' "$exchange_root")" = "770"
getfacl -cp "$exchange_root" | grep -qx 'user:lan-chat-admin:rwx'
getfacl -cp "$exchange_root" | grep -qx 'default:user:lan-chat:rwx'
getfacl -cp "$exchange_root" | grep -qx 'default:user:lan-chat-admin:rwx'

echo "[9/10] systemd 仅放行受控写目录"
systemctl cat lan-chat.service | grep -Fqx 'ReadWritePaths=/data/openclaw/lan-chat/exchange'

echo "[10/10] Control UI 未通过应用端口暴露"
status="$(curl --silent --output /dev/null --write-out '%{http_code}' --max-time 5 "${app_url}/__openclaw_control_ui_probe__")"
test "$status" = "200"
body="$(curl --silent --max-time 5 "${app_url}/__openclaw_control_ui_probe__")"
if echo "$body" | grep -qi 'OpenClaw Control UI'; then
    echo "失败：疑似暴露 Control UI" >&2
    exit 1
fi

echo "服务器只读验收检查通过"
