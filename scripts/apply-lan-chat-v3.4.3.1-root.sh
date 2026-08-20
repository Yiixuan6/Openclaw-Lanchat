#!/usr/bin/env bash
set -euo pipefail

expected_binary_sha256="b80148f6b461cc3e4318e6237c11a1592a8cb593f53f4840b8c10bc2da794b1a"
expected_artifact_sha256="c8832a7825202b8425baa8e209db10af9fc541ecfcc42991316bc6c596722acf"
expected_tools_sha256="8a5c0c021acc20ee145fcbb24b31c76ca77eddcf9e01dbd67089167e908aab38"
expected_assistant_agents_sha256="14d89fb88c90740386ee3f646e37d3de4c684d08abb36a74eac2a1579628393c"
expected_technology_agents_sha256="0fcb804974901350a08c0cec78ae87c1b632cd18106a633d4df30867293c0519"
expected_business_agents_sha256="ca678c521d38c9ecb6097ef643984d126ea78c270bbbbdac7a01b4c5e1c3d111"
operator_user="${LAN_CHAT_OPERATOR_USER:-lan-chat-admin}"
operator_group="${LAN_CHAT_OPERATOR_GROUP:-${operator_user}}"
operator_home="${LAN_CHAT_OPERATOR_HOME:-/home/${operator_user}}"
stage_root="${LAN_CHAT_STAGE_ROOT:-${operator_home}/lan-chat-v3.4.3.1-stage}"
stage_binary="${stage_root}/lan-chat"
stage_artifact="${stage_root}/lan-artifact"
stage_tools="${stage_root}/TOOLS.md"
stage_assistant_agents="${stage_root}/AGENTS-assistant.md"
stage_technology_agents="${stage_root}/AGENTS-technology.md"
stage_business_agents="${stage_root}/AGENTS-business.md"
current_binary="/data/openclaw/lan-chat/app/lan-chat"
current_artifact="${LAN_CHAT_ARTIFACT_PATH:-${operator_home}/bin/lan-artifact}"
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
health_url="${LAN_CHAT_HEALTH_URL:-http://127.0.0.1:26010/api/health}"
openclaw_cli="${LAN_CHAT_OPENCLAW_CLI:-${operator_home}/.npm-global/bin/openclaw}"
openclaw_config="${LAN_CHAT_OPENCLAW_CONFIG:-${operator_home}/.openclaw/openclaw.json}"
openclaw_batch="${operator_home}/.openclaw/.lan-chat-v3.4.3.1.batch.json"

if [[ "$(id -u)" -ne 0 ]]; then
  printf '必须使用 sudo/root 执行本脚本。\n' >&2
  exit 1
fi
if ! id "${operator_user}" >/dev/null 2>&1; then
  printf '部署操作账号不存在：%s\n' "${operator_user}" >&2
  exit 1
fi

for required in "${stage_binary}" "${stage_artifact}" "${stage_tools}" "${stage_assistant_agents}" "${stage_technology_agents}" "${stage_business_agents}" "${current_binary}" "${current_artifact}" "${assistant_tools}" "${technology_tools}" "${business_tools}" "${assistant_agents}" "${technology_agents}" "${business_agents}" "${database}" "${openclaw_cli}" "${openclaw_config}"; do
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
for required_command in awk cp curl date dirname du env getfacl grep id install python3 rm runuser seq setfacl sha256sum sleep systemctl; do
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
backup="${backup_root}/lan-chat-before-v3.4.3.1-${stamp}"
install -d -o root -g root -m 0700 "${backup}"
getfacl -p "${exchange_root}" > "${backup}/exchange-root.acl"

service_stopped=0
deployment_started=0
rollback() {
  status=$?
  trap - ERR
  set +e
  printf '智联 Agent V3.4.3.1 部署失败，开始恢复上一版本程序、文件工具和 OpenClaw 配置。\n' >&2
  if [[ "${service_stopped}" -eq 0 ]]; then systemctl stop lan-chat.service >/dev/null 2>&1; fi
  if [[ "${deployment_started}" -eq 1 ]]; then
    install -o root -g lan-chat -m 0750 "${backup}/lan-chat-previous" "${current_binary}"
    install -o "${operator_user}" -g "${operator_group}" -m 0755 "${backup}/lan-artifact" "${current_artifact}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/TOOLS-assistant.md" "${assistant_tools}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/TOOLS-technology.md" "${technology_tools}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/TOOLS-business.md" "${business_tools}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/AGENTS-assistant.md" "${assistant_agents}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/AGENTS-technology.md" "${technology_agents}"
    install -o "${operator_user}" -g "${operator_group}" -m 0644 "${backup}/AGENTS-business.md" "${business_agents}"
    install -o "${operator_user}" -g "${operator_group}" -m 0600 "${backup}/openclaw.json" "${openclaw_config}"
    setfacl --restore="${backup}/exchange-root.acl" >/dev/null 2>&1 || true
  fi
  rm -f -- "${openclaw_batch}"
  systemctl start lan-chat.service
  operator_uid="$(id -u "${operator_user}")"
  runuser -u "${operator_user}" -- env XDG_RUNTIME_DIR="/run/user/${operator_uid}" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/${operator_uid}/bus" systemctl --user restart openclaw-gateway.service >/dev/null 2>&1 || true
  printf '已恢复上一版本程序、文件工具和 OpenClaw 配置。schema v7 和用户数据保持不变。完整诊断备份目录：%s\n' "${backup}" >&2
  exit "${status}"
}
trap rollback ERR

systemctl stop lan-chat.service
service_stopped=1
install -m 0750 "${current_binary}" "${backup}/lan-chat-previous"
install -m 0755 "${current_artifact}" "${backup}/lan-artifact"
install -m 0644 "${assistant_tools}" "${backup}/TOOLS-assistant.md"
install -m 0644 "${technology_tools}" "${backup}/TOOLS-technology.md"
install -m 0644 "${business_tools}" "${backup}/TOOLS-business.md"
install -m 0644 "${assistant_agents}" "${backup}/AGENTS-assistant.md"
install -m 0644 "${technology_agents}" "${backup}/AGENTS-technology.md"
install -m 0644 "${business_agents}" "${backup}/AGENTS-business.md"
install -m 0600 "${openclaw_config}" "${backup}/openclaw.json"
"${current_binary}" db backup --db "${database}" --output "${backup}/lan-chat-schema-v7.sqlite"
cp -a --reflink=auto "${storage_root}" "${backup}/data"
sha256sum "${backup}/lan-chat-previous" "${backup}/lan-chat-schema-v7.sqlite" "${backup}/lan-artifact" "${backup}/TOOLS-assistant.md" "${backup}/TOOLS-technology.md" "${backup}/TOOLS-business.md" "${backup}/AGENTS-assistant.md" "${backup}/AGENTS-technology.md" "${backup}/AGENTS-business.md" "${backup}/openclaw.json" > "${backup}/SHA256SUMS"
du -sh "${backup}/data" > "${backup}/DATA-SIZE.txt"

deployment_started=1
install -o root -g lan-chat -m 0750 "${stage_binary}" "${current_binary}"
install -o root -g root -m 0755 "${stage_artifact}" "${current_artifact}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_tools}" "${assistant_tools}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_tools}" "${technology_tools}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_tools}" "${business_tools}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_assistant_agents}" "${assistant_agents}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_technology_agents}" "${technology_agents}"
install -o "${operator_user}" -g "${operator_group}" -m 0644 "${stage_business_agents}" "${business_agents}"
setfacl -m "u:${operator_user}:rwx,m:rwx" "${exchange_root}"
setfacl -d -m "u:lan-chat:rwx,u:${operator_user}:rwx,m:rwx" "${exchange_root}"

python3 - "${openclaw_config}" "${backup}/openclaw-artifact-profile.batch.json" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as handle:
    config = json.load(handle)
agents = config.get("agents", {}).get("list", [])
targets = {"lan-assistant", "lan-technology", "lan-business"}
operations = []
found = set()
for index, agent in enumerate(agents):
    agent_id = agent.get("id")
    if agent_id not in targets:
        continue
    found.add(agent_id)
    base = f"agents.list[{index}].tools.exec.safeBinProfiles.lan-artifact"
    operations.extend([
        {"path": base + ".minPositional", "value": 2},
        {"path": base + ".maxPositional", "value": 2},
        {"path": base + ".allowedValueFlags", "value": []},
    ])
missing = sorted(targets - found)
if missing:
    raise SystemExit("缺少 LAN Agent OpenClaw 配置：" + ", ".join(missing))
with open(sys.argv[2], "w", encoding="utf-8") as handle:
    json.dump(operations, handle, ensure_ascii=False, indent=2)
PY
install -o "${operator_user}" -g "${operator_group}" -m 0600 "${backup}/openclaw-artifact-profile.batch.json" "${openclaw_batch}"
runuser -u "${operator_user}" -- env HOME="${operator_home}" "${openclaw_cli}" config set --batch-file "${openclaw_batch}"
runuser -u "${operator_user}" -- env HOME="${operator_home}" "${openclaw_cli}" config validate
rm -f -- "${openclaw_batch}"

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
getfacl -cp "${exchange_root}" | grep -qx "user:${operator_user}:rwx"
getfacl -cp "${exchange_root}" | grep -qx 'default:user:lan-chat:rwx'
getfacl -cp "${exchange_root}" | grep -qx "default:user:${operator_user}:rwx"

systemctl start lan-chat.service
service_stopped=0
operator_uid="$(id -u "${operator_user}")"
runuser -u "${operator_user}" -- env XDG_RUNTIME_DIR="/run/user/${operator_uid}" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/${operator_uid}/bus" systemctl --user restart openclaw-gateway.service
healthy=0
for _ in $(seq 1 20); do
  if curl --fail --silent --show-error --max-time 3 "${health_url}" > "${backup}/health-v3.4.3.1.json"; then healthy=1; break; fi
  sleep 1
done
if [[ "${healthy}" -ne 1 ]]; then
  printf '智联 Agent V3.4.3.1 健康检查未通过。\n' >&2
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
runuser -u lan-chat -- "${current_binary}" user count --db "${database}" > "${backup}/user-count-after-v3.4.3.1.txt"
systemctl is-active --quiet lan-chat.service
runuser -u "${operator_user}" -- env XDG_RUNTIME_DIR="/run/user/${operator_uid}" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/${operator_uid}/bus" systemctl --user is-active --quiet openclaw-gateway.service

trap - ERR
printf '智联 Agent V3.4.3.1 部署完成。\n完整回滚备份：%s\n' "${backup}"
