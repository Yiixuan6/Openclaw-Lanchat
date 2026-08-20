#!/usr/bin/env bash
set -euo pipefail

expected_binary_sha256="ca6a195af564513e1ac98f8c90980f65657793c183979af775587de9f3ac0386"
expected_account_ui_sha256="9e857aa07cd4b7c324ed36a9fc467d6e5767479d69a625b770e59f57ae7162e3"
expected_lan_user_sha256="cbb80036cd25f5f9cba815086ff8a7cc323084eecb3d1f620cd1ce55cf2a9c07"
stage_root="/home/lan-chat-admin/lan-chat-v3.4.0-stage"
stage_binary="${stage_root}/lan-chat"
stage_account_ui="${stage_root}/lan-chat-account-ui.sh"
stage_lan_user="${stage_root}/lan-user"
current_binary="/data/openclaw/lan-chat/app/lan-chat"
current_account_ui="/home/lan-chat-admin/lan-chat-account-ui.sh"
current_lan_user="/home/lan-chat-admin/bin/lan-user"
database="/data/openclaw/lan-chat/data/lan-chat.sqlite"
storage_root="/data/openclaw/lan-chat/data"
backup_root="/data/openclaw/lan-chat/backups"
health_url="http://192.0.2.10:26010/api/health"

if [[ "$(id -u)" -ne 0 ]]; then
  printf '必须使用 sudo/root 执行本脚本。\n' >&2
  exit 1
fi

for required in "${stage_binary}" "${stage_account_ui}" "${stage_lan_user}" "${current_binary}" "${database}"; do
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
for required_command in awk cp curl date dirname du install python3 rm runuser seq sha256sum sleep systemctl; do
  command -v "${required_command}" >/dev/null 2>&1 || { printf '缺少系统命令：%s\n' "${required_command}" >&2; exit 1; }
done

verify_hash() {
  local path="$1"
  local expected="$2"
  if [[ "$(sha256sum "${path}" | awk '{print $1}')" != "${expected}" ]]; then
    printf '拒绝部署：候选文件 SHA256 不匹配：%s\n' "${path}" >&2
    exit 1
  fi
}
verify_hash "${stage_binary}" "${expected_binary_sha256}"
verify_hash "${stage_account_ui}" "${expected_account_ui_sha256}"
verify_hash "${stage_lan_user}" "${expected_lan_user_sha256}"
systemctl is-active --quiet lan-chat.service

active_tasks="$(python3 - "${database}" <<'PY'
import sqlite3
import sys
connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
print(connection.execute("SELECT COUNT(*) FROM tasks WHERE status IN ('queued', 'running')").fetchone()[0])
PY
)"
if [[ "${active_tasks}" != "0" ]]; then
  printf '拒绝部署：当前有 %s 个排队或运行中的后台任务。\n' "${active_tasks}" >&2
  exit 1
fi

stamp="$(date +%Y%m%d-%H%M%S)"
backup="${backup_root}/lan-chat-before-v3.4.0-${stamp}"
install -d -o root -g root -m 0700 "${backup}"

service_stopped=0
deployment_started=0
rollback() {
  status=$?
  trap - ERR
  set +e
  printf '智联 Agent V3.4.0 部署失败，开始恢复 V3.3.4。\n' >&2
  if [[ "${service_stopped}" -eq 0 ]]; then systemctl stop lan-chat.service >/dev/null 2>&1; fi
  if [[ "${deployment_started}" -eq 1 ]]; then
    install -o root -g lan-chat -m 0750 "${backup}/lan-chat-v3.3.4" "${current_binary}"
		rm -f "${database}-wal" "${database}-shm"
    install -o lan-chat -g lan-chat -m 0600 "${backup}/lan-chat-schema-v6.sqlite" "${database}"
    if [[ -f "${backup}/lan-chat-account-ui.sh" ]]; then install -o root -g root -m 0755 "${backup}/lan-chat-account-ui.sh" "${current_account_ui}"; fi
    if [[ -f "${backup}/lan-user" ]]; then install -o root -g root -m 0755 "${backup}/lan-user" "${current_lan_user}"; fi
  fi
  systemctl start lan-chat.service
  printf '已恢复 V3.3.4。完整诊断备份目录：%s\n' "${backup}" >&2
  exit "${status}"
}
trap rollback ERR

systemctl stop lan-chat.service
service_stopped=1
install -m 0750 "${current_binary}" "${backup}/lan-chat-v3.3.4"
if [[ -f "${current_account_ui}" ]]; then install -m 0755 "${current_account_ui}" "${backup}/lan-chat-account-ui.sh"; fi
if [[ -f "${current_lan_user}" ]]; then install -m 0755 "${current_lan_user}" "${backup}/lan-user"; fi
"${current_binary}" db backup --db "${database}" --output "${backup}/lan-chat-schema-v6.sqlite"
cp -a --reflink=auto "${storage_root}" "${backup}/data"
sha256sum "${backup}/lan-chat-v3.3.4" "${backup}/lan-chat-schema-v6.sqlite" > "${backup}/SHA256SUMS"
du -sh "${backup}/data" > "${backup}/DATA-SIZE.txt"

deployment_started=1
install -o root -g lan-chat -m 0750 "${stage_binary}" "${current_binary}"
install -o root -g root -m 0755 "${stage_account_ui}" "${current_account_ui}"
if [[ ! -d "$(dirname "${current_lan_user}")" ]]; then
  install -d -o lan-chat-admin -g lan-chat-admin -m 0755 "$(dirname "${current_lan_user}")"
fi
install -o root -g root -m 0755 "${stage_lan_user}" "${current_lan_user}"
verify_hash "${current_binary}" "${expected_binary_sha256}"
verify_hash "${current_account_ui}" "${expected_account_ui_sha256}"
verify_hash "${current_lan_user}" "${expected_lan_user_sha256}"

systemctl start lan-chat.service
service_stopped=0
healthy=0
for _ in $(seq 1 20); do
  if curl --fail --silent --show-error --max-time 3 "${health_url}" > "${backup}/health-v3.4.0.json"; then healthy=1; break; fi
  sleep 1
done
if [[ "${healthy}" -ne 1 ]]; then
  printf '智联 Agent V3.4.0 健康检查未通过。\n' >&2
  exit 1
fi

"${current_binary}" db check --db "${database}"
python3 - "${database}" <<'PY'
import sqlite3
import sys
connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
version = connection.execute("PRAGMA user_version").fetchone()[0]
columns = {row[1] for row in connection.execute("PRAGMA table_info(users)")}
tables = {row[0] for row in connection.execute("SELECT name FROM sqlite_master WHERE type='table'")}
if version != 7 or "nickname" not in columns or "user_memories" not in tables:
    raise SystemExit(f"schema 验证失败：version={version}, nickname={'nickname' in columns}, user_memories={'user_memories' in tables}")
print("数据库 schema v7、昵称和账号记忆状态表：ok")
PY
runuser -u lan-chat -- "${current_binary}" user count --db "${database}" > "${backup}/user-count-after-v3.4.0.txt"
"${current_account_ui}" --check
systemctl is-active --quiet lan-chat.service

trap - ERR
printf '智联 Agent V3.4.0 部署完成。\n完整回滚备份：%s\n' "${backup}"
