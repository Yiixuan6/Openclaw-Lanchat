#!/usr/bin/env bash
set -euo pipefail

expected_binary_sha256="3b6039903b3274694247acb373495c10a7541336ae01f206e562b36b16000126"
expected_artifact_sha256="dfa4582bc53c113549fd3832369b6e5ddf9275ab0cdabc4138b080a8d5c79db5"
expected_tools_sha256="908e3b3fe8f798b38e1d83fc7f87b0b2fa49d8e353687651ef31b3260621540b"
expected_assistant_agents_sha256="540401791bb12c6a95ff767eb6136b921518634e8556b38ae078524def113596"
expected_technology_agents_sha256="9e42ad77207b58b7567ae2a7ff7ba9d684019445065273d0521c0f479d87e691"
expected_business_agents_sha256="aeb2c295daa2f2111ff30fd01b9e109747f2f2bdddc0d02e9be7bd58d7c3790a"
stage_root="/home/lan-chat-admin/lan-chat-v3.4.2-stage"
stage_binary="${stage_root}/lan-chat"
stage_artifact="${stage_root}/lan-artifact"
stage_tools="${stage_root}/TOOLS.md"
stage_assistant_agents="${stage_root}/AGENTS-assistant.md"
stage_technology_agents="${stage_root}/AGENTS-technology.md"
stage_business_agents="${stage_root}/AGENTS-business.md"
current_binary="/data/openclaw/lan-chat/app/lan-chat"
current_artifact="/home/lan-chat-admin/bin/lan-artifact"
assistant_tools="/data/openclaw/lan-chat/agent-workspace/TOOLS.md"
technology_tools="/data/openclaw/lan-chat/agent-workspace-technology/TOOLS.md"
business_tools="/data/openclaw/lan-chat/agent-workspace-business/TOOLS.md"
assistant_agents="/data/openclaw/lan-chat/agent-workspace/AGENTS.md"
technology_agents="/data/openclaw/lan-chat/agent-workspace-technology/AGENTS.md"
business_agents="/data/openclaw/lan-chat/agent-workspace-business/AGENTS.md"
database="/data/openclaw/lan-chat/data/lan-chat.sqlite"
storage_root="/data/openclaw/lan-chat/data"
exchange_root="/data/openclaw/lan-chat/exchange"
backup_root="/data/openclaw/lan-chat/backups"
health_url="http://192.0.2.10:26010/api/health"

if [[ "$(id -u)" -ne 0 ]]; then
  printf '必须使用 sudo/root 执行本脚本。\n' >&2
  exit 1
fi

for required in "${stage_binary}" "${stage_artifact}" "${stage_tools}" "${stage_assistant_agents}" "${stage_technology_agents}" "${stage_business_agents}" "${current_binary}" "${current_artifact}" "${assistant_tools}" "${technology_tools}" "${business_tools}" "${assistant_agents}" "${technology_agents}" "${business_agents}" "${database}"; do
  if [[ ! -f "${required}" ]]; then
    printf '缺少部署文件：%s\n' "${required}" >&2
    exit 1
  fi
done
for required_directory in "${storage_root}" "${exchange_root}" "${backup_root}"; do
  if [[ ! -d "${required_directory}" ]]; then
    printf '缺少服务器目录：%s\n' "${required_directory}" >&2
    exit 1
  fi
done
for required_command in awk cp curl date dirname du getfacl grep install python3 runuser seq setfacl sha256sum sleep systemctl; do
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
verify_hash "${stage_artifact}" "${expected_artifact_sha256}"
verify_hash "${stage_tools}" "${expected_tools_sha256}"
verify_hash "${stage_assistant_agents}" "${expected_assistant_agents_sha256}"
verify_hash "${stage_technology_agents}" "${expected_technology_agents_sha256}"
verify_hash "${stage_business_agents}" "${expected_business_agents_sha256}"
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
backup="${backup_root}/lan-chat-before-v3.4.2-${stamp}"
install -d -o root -g root -m 0700 "${backup}"
getfacl -p "${exchange_root}" > "${backup}/exchange-root.acl"

service_stopped=0
deployment_started=0
rollback() {
  status=$?
  trap - ERR
  set +e
  printf '智联 Agent V3.4.2 部署失败，开始恢复 V3.4.1 程序和文件工具。\n' >&2
  if [[ "${service_stopped}" -eq 0 ]]; then systemctl stop lan-chat.service >/dev/null 2>&1; fi
  if [[ "${deployment_started}" -eq 1 ]]; then
    install -o root -g lan-chat -m 0750 "${backup}/lan-chat-v3.4.1" "${current_binary}"
    install -o lan-chat-admin -g lan-chat-admin -m 0755 "${backup}/lan-artifact" "${current_artifact}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/TOOLS-assistant.md" "${assistant_tools}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/TOOLS-technology.md" "${technology_tools}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/TOOLS-business.md" "${business_tools}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/AGENTS-assistant.md" "${assistant_agents}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/AGENTS-technology.md" "${technology_agents}"
    install -o lan-chat-admin -g lan-chat-admin -m 0644 "${backup}/AGENTS-business.md" "${business_agents}"
    setfacl --restore="${backup}/exchange-root.acl" >/dev/null 2>&1 || true
  fi
  systemctl start lan-chat.service
  printf '已恢复 V3.4.1 程序和文件工具。schema v7 和用户数据保持不变。完整诊断备份目录：%s\n' "${backup}" >&2
  exit "${status}"
}
trap rollback ERR

systemctl stop lan-chat.service
service_stopped=1
install -m 0750 "${current_binary}" "${backup}/lan-chat-v3.4.1"
install -m 0755 "${current_artifact}" "${backup}/lan-artifact"
install -m 0644 "${assistant_tools}" "${backup}/TOOLS-assistant.md"
install -m 0644 "${technology_tools}" "${backup}/TOOLS-technology.md"
install -m 0644 "${business_tools}" "${backup}/TOOLS-business.md"
install -m 0644 "${assistant_agents}" "${backup}/AGENTS-assistant.md"
install -m 0644 "${technology_agents}" "${backup}/AGENTS-technology.md"
install -m 0644 "${business_agents}" "${backup}/AGENTS-business.md"
"${current_binary}" db backup --db "${database}" --output "${backup}/lan-chat-schema-v7.sqlite"
cp -a --reflink=auto "${storage_root}" "${backup}/data"
sha256sum "${backup}/lan-chat-v3.4.1" "${backup}/lan-chat-schema-v7.sqlite" "${backup}/lan-artifact" "${backup}/TOOLS-assistant.md" "${backup}/TOOLS-technology.md" "${backup}/TOOLS-business.md" "${backup}/AGENTS-assistant.md" "${backup}/AGENTS-technology.md" "${backup}/AGENTS-business.md" > "${backup}/SHA256SUMS"
du -sh "${backup}/data" > "${backup}/DATA-SIZE.txt"

deployment_started=1
install -o root -g lan-chat -m 0750 "${stage_binary}" "${current_binary}"
install -o root -g root -m 0755 "${stage_artifact}" "${current_artifact}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_tools}" "${assistant_tools}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_tools}" "${technology_tools}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_tools}" "${business_tools}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_assistant_agents}" "${assistant_agents}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_technology_agents}" "${technology_agents}"
install -o lan-chat-admin -g lan-chat-admin -m 0644 "${stage_business_agents}" "${business_agents}"
setfacl -m u:lan-chat-admin:rwx,m:rwx "${exchange_root}"
setfacl -d -m u:lan-chat:rwx,u:lan-chat-admin:rwx,m:rwx "${exchange_root}"

verify_hash "${current_binary}" "${expected_binary_sha256}"
verify_hash "${current_artifact}" "${expected_artifact_sha256}"
verify_hash "${assistant_tools}" "${expected_tools_sha256}"
verify_hash "${technology_tools}" "${expected_tools_sha256}"
verify_hash "${business_tools}" "${expected_tools_sha256}"
verify_hash "${assistant_agents}" "${expected_assistant_agents_sha256}"
verify_hash "${technology_agents}" "${expected_technology_agents_sha256}"
verify_hash "${business_agents}" "${expected_business_agents_sha256}"
python3 - "${current_artifact}" <<'PY'
import ast
import pathlib
import sys
ast.parse(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
print("lan-artifact 语法检查：ok")
PY
getfacl -cp "${exchange_root}" | grep -qx 'user:lan-chat-admin:rwx'
getfacl -cp "${exchange_root}" | grep -qx 'default:user:lan-chat:rwx'
getfacl -cp "${exchange_root}" | grep -qx 'default:user:lan-chat-admin:rwx'

systemctl start lan-chat.service
service_stopped=0
healthy=0
for _ in $(seq 1 20); do
  if curl --fail --silent --show-error --max-time 3 "${health_url}" > "${backup}/health-v3.4.2.json"; then healthy=1; break; fi
  sleep 1
done
if [[ "${healthy}" -ne 1 ]]; then
  printf '智联 Agent V3.4.2 健康检查未通过。\n' >&2
  exit 1
fi

"${current_binary}" db check --db "${database}"
python3 - "${database}" <<'PY'
import sqlite3
import sys
connection = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
version = connection.execute("PRAGMA user_version").fetchone()[0]
if version != 7:
    raise SystemExit(f"schema 验证失败：version={version}")
print("数据库 schema v7：ok")
PY
runuser -u lan-chat -- "${current_binary}" user count --db "${database}" > "${backup}/user-count-after-v3.4.2.txt"
systemctl is-active --quiet lan-chat.service

trap - ERR
printf '智联 Agent V3.4.2 部署完成。\n完整回滚备份：%s\n' "${backup}"
