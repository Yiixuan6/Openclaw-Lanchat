#!/usr/bin/env bash
set -euo pipefail

expected_binary_sha256="492515384f0ca65a7436d4b2c7f4e34015c2dfc3b35bb301deb9df4e540299b5"
stage_root="/home/lan-chat-admin/lan-chat-v3.3.4-stage"
stage_binary="${stage_root}/lan-chat"
current_binary="/data/openclaw/lan-chat/app/lan-chat"
database="/data/openclaw/lan-chat/data/lan-chat.sqlite"
storage_root="/data/openclaw/lan-chat/data"
backup_root="/data/openclaw/lan-chat/backups"
health_url="http://192.0.2.10:26010/api/health"

if [[ "$(id -u)" -ne 0 ]]; then
  printf '必须使用 sudo/root 执行本脚本。\n' >&2
  exit 1
fi

for required in "${stage_binary}" "${current_binary}" "${database}"; do
  if [[ ! -f "${required}" ]]; then
    printf '缺少部署文件：%s\n' "${required}" >&2
    exit 1
  fi
done
for required_directory in "${storage_root}" "${backup_root}"; do
  if [[ ! -d "${required_directory}" ]]; then
    printf '缺少服务器目录：%s\n' "${required_directory}" >&2
    exit 1
  fi
done
for required_command in cp curl date du install python3 runuser seq sha256sum systemctl; do
  if ! command -v "${required_command}" >/dev/null 2>&1; then
    printf '缺少系统命令：%s\n' "${required_command}" >&2
    exit 1
  fi
done

actual_binary_sha256="$(sha256sum "${stage_binary}" | awk '{print $1}')"
if [[ "${actual_binary_sha256}" != "${expected_binary_sha256}" ]]; then
  printf '拒绝部署：候选二进制 SHA256 不匹配。\n' >&2
  exit 1
fi
systemctl is-active --quiet lan-chat.service

active_tasks="$(python3 - "${database}" <<'PY'
import sqlite3
import sys

connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
print(connection.execute(
    "SELECT COUNT(*) FROM tasks WHERE status IN ('queued', 'running')"
).fetchone()[0])
PY
)"
if [[ "${active_tasks}" != "0" ]]; then
  printf '拒绝部署：当前有 %s 个排队或运行中的后台任务。\n' "${active_tasks}" >&2
  exit 1
fi

stamp="$(date +%Y%m%d-%H%M%S)"
backup="${backup_root}/lan-chat-before-v3.3.4-${stamp}"
install -d -o root -g root -m 0700 "${backup}"

service_stopped=0
binary_changed=0
rollback() {
  status=$?
  trap - ERR
  set +e
  printf '智联 Agent V3.3.4 部署失败，开始恢复 V3.3.3。\n' >&2
  if [[ "${service_stopped}" -eq 0 ]]; then
    systemctl stop lan-chat.service >/dev/null 2>&1
  fi
  if [[ "${binary_changed}" -eq 1 && -f "${backup}/lan-chat-v3.3.3" ]]; then
    install -o root -g lan-chat -m 0750 "${backup}/lan-chat-v3.3.3" "${current_binary}"
  fi
  systemctl start lan-chat.service
  printf '已恢复 V3.3.3。完整诊断备份目录：%s\n' "${backup}" >&2
  exit "${status}"
}
trap rollback ERR

systemctl stop lan-chat.service
service_stopped=1
install -m 0750 "${current_binary}" "${backup}/lan-chat-v3.3.3"
"${current_binary}" db backup --db "${database}" --output "${backup}/lan-chat-schema-v6.sqlite"
cp -a --reflink=auto "${storage_root}" "${backup}/data"
sha256sum "${backup}/lan-chat-v3.3.3" "${backup}/lan-chat-schema-v6.sqlite" > "${backup}/SHA256SUMS"
du -sh "${backup}/data" > "${backup}/DATA-SIZE.txt"

install -o root -g lan-chat -m 0750 "${stage_binary}" "${current_binary}"
binary_changed=1
if [[ "$(sha256sum "${current_binary}" | awk '{print $1}')" != "${expected_binary_sha256}" ]]; then
  printf '安装后二进制 SHA256 不匹配。\n' >&2
  exit 1
fi

systemctl start lan-chat.service
service_stopped=0
healthy=0
for _ in $(seq 1 20); do
  if curl --fail --silent --show-error --max-time 3 "${health_url}" > "${backup}/health-v3.3.4.json"; then
    healthy=1
    break
  fi
  sleep 1
done
if [[ "${healthy}" -ne 1 ]]; then
    printf '智联 Agent V3.3.4 健康检查未通过。\n' >&2
  exit 1
fi

"${current_binary}" db check --db "${database}"
schema_version="$(python3 - "${database}" <<'PY'
import sqlite3
import sys

connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
print(connection.execute("PRAGMA user_version").fetchone()[0])
PY
)"
if [[ "${schema_version}" != "6" ]]; then
  printf '数据库 schema 版本错误：%s\n' "${schema_version}" >&2
  exit 1
fi
runuser -u lan-chat -- "${current_binary}" user count --db "${database}" > "${backup}/user-count-after-v3.3.4.txt"
systemctl is-active --quiet lan-chat.service

trap - ERR
printf '智联 Agent V3.3.4 部署完成。\n完整回滚备份：%s\n' "${backup}"
