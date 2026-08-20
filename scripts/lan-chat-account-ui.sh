#!/usr/bin/env bash
set -euo pipefail

binary="${LAN_CHAT_BINARY:-/data/openclaw/lan-chat/app/lan-chat}"
database="${LAN_CHAT_DB_PATH:-/data/openclaw/lan-chat/data/lan-chat.sqlite}"
storage_root="${LAN_CHAT_STORAGE_ROOT:-/data/openclaw/lan-chat/data}"
backup_root="/data/openclaw/lan-chat/backups"

blue=$'\033[1;34m'
green=$'\033[1;32m'
yellow=$'\033[1;33m'
red=$'\033[1;31m'
dim=$'\033[2m'
reset=$'\033[0m'
lan_chat_stopped=0

cleanup() {
  if [[ "${lan_chat_stopped}" -eq 1 ]]; then
    systemctl start lan-chat.service >/dev/null 2>&1 || true
  fi
  printf '%s' "${reset}"
}
trap cleanup EXIT

draw_header() {
  clear
  printf '%s\n' "${blue}╔══════════════════════════════════════════════╗${reset}"
  printf '%s\n' "${blue}║          LAN Chat 账号管理界面              ║${reset}"
  printf '%s\n' "${blue}╚══════════════════════════════════════════════╝${reset}"
  printf '\n'
}

pause() {
  printf '\n%s按 Enter 键返回主菜单…%s' "${dim}" "${reset}"
  IFS= read -r _
}

read_required_username() {
  local prompt="$1"
  local value=""
  while true; do
    printf '%s\n> ' "${prompt}"
    IFS= read -r value
    value="${value,,}"
    if [[ "${value}" =~ ^[a-z0-9][a-z0-9._-]{2,31}$ ]]; then
      REPLY="${value}"
      return
    fi
    printf '%s用户名格式不正确，请重新输入。%s\n\n' "${red}" "${reset}"
  done
}

read_required_nickname() {
  local prompt="$1"
  local value=""
  while true; do
    printf '%s\n> ' "${prompt}"
    IFS= read -r value
    if [[ -n "${value}" && ${#value} -le 32 && ! "${value}" =~ [[:cntrl:]] ]]; then
      REPLY="${value}"
      return
    fi
    printf '%s昵称必须为 1–32 个字符且不能包含控制字符，请重新输入。%s\n\n' "${red}" "${reset}"
  done
}

select_department() {
  printf '\n请选择账号部门：\n'
  printf '  %s1%s  技术部门  → 技术Agent / V4 Flash\n' "${blue}" "${reset}"
  printf '  %s2%s  办公部门  → 办公Agent / V4 Flash\n' "${blue}" "${reset}"
  printf '  %s3%s  市场部门  → 市场Agent / V4 Flash\n' "${blue}" "${reset}"
  while true; do
    printf '> '
    IFS= read -r choice
    case "${choice}" in
      1) selected_department="technology"; selected_department_name="技术部门"; return ;;
      2) selected_department="business"; selected_department_name="办公部门"; return ;;
      3) selected_department="market"; selected_department_name="市场部门"; return ;;
      *) printf '%s请输入 1、2 或 3。%s\n' "${red}" "${reset}" ;;
    esac
  done
}

create_user() {
  draw_header
  printf '%s新建用户%s\n\n' "${blue}" "${reset}"
  printf '%s说明：%s账号用于登录，昵称用于界面显示；密码将在确认后隐藏输入两次。\n\n' "${yellow}" "${reset}"
  read_required_username "用户名（3–32 位，可用小写字母、数字、点、下划线、连字符）："
  local username="${REPLY}"
  read_required_nickname "昵称（1–32 个字符，可与其他用户重复）："
  local nickname="${REPLY}"
  selected_department=""
  selected_department_name=""
  select_department
  printf '\n即将创建：\n'
  printf '  昵称：  %s%s%s\n' "${green}" "${nickname}" "${reset}"
  printf '  用户名：%s%s%s\n' "${green}" "${username}" "${reset}"
  printf '  部门：  %s%s%s\n' "${green}" "${selected_department_name}" "${reset}"
  printf '\n确认创建？[y/N] '
  IFS= read -r confirm
  if [[ ! "${confirm}" =~ ^[Yy]$ ]]; then
    printf '%s已取消本次创建。%s\n' "${yellow}" "${reset}"
    pause
    return
  fi
  printf '\n%s请按提示输入并确认密码；输入时终端不会显示字符。%s\n\n' "${yellow}" "${reset}"
  if runuser -u lan-chat -- "${binary}" user add --db "${database}" --username "${username}" --nickname "${nickname}" --department "${selected_department}"; then
    printf '\n%s账号创建成功。%s\n' "${green}" "${reset}"
  else
    local status=$?
    printf '\n%s账号创建失败，请查看上方错误信息。%s\n错误码：%d\n' "${red}" "${reset}" "${status}"
  fi
  pause
}

modify_user() {
  draw_header
  printf '%s修改账号和密码%s\n\n' "${blue}" "${reset}"
  printf '%s说明：%s只需输入原账号，不需要原密码。\n' "${yellow}" "${reset}"
  printf '修改后，原有昵称、记忆、对话、任务和文件都会保留；旧登录会话将退出。\n\n'
  read_required_username "请输入原账号："
  local original_username="${REPLY}"
  local new_username=""
  while true; do
    printf '\n请输入新账号（直接按 Enter 保留原账号）：\n> '
    IFS= read -r new_username
    new_username="${new_username,,}"
    if [[ -z "${new_username}" ]]; then new_username="${original_username}"; break; fi
    if [[ "${new_username}" =~ ^[a-z0-9][a-z0-9._-]{2,31}$ ]]; then break; fi
    printf '%s新账号格式不正确，请重新输入。%s\n' "${red}" "${reset}"
  done
  printf '\n即将修改：\n  原账号：%s%s%s\n  新账号：%s%s%s\n  新密码：确认后隐藏输入两次\n' "${yellow}" "${original_username}" "${reset}" "${green}" "${new_username}" "${reset}"
  printf '\n确认修改？[y/N] '
  IFS= read -r confirm
  if [[ ! "${confirm}" =~ ^[Yy]$ ]]; then printf '%s已取消本次修改。%s\n' "${yellow}" "${reset}"; pause; return; fi
  printf '\n%s请设置新密码；输入时终端不会显示字符。%s\n\n' "${yellow}" "${reset}"
  if runuser -u lan-chat -- "${binary}" user update --db "${database}" --username "${original_username}" --new-username "${new_username}"; then
    printf '\n%s账号修改成功，原有数据已保留。%s\n' "${green}" "${reset}"
  else
    local status=$?
    printf '\n%s账号修改失败，未对账号数据进行部分修改。%s\n错误码：%d\n' "${red}" "${reset}" "${status}"
  fi
  pause
}

modify_nickname() {
  draw_header
  printf '%s修改用户昵称%s\n\n' "${blue}" "${reset}"
  printf '%s说明：%s昵称只影响显示，不改变登录账号、用户 ID、记忆目录或当前登录会话。\n\n' "${yellow}" "${reset}"
  read_required_username "请输入账号："
  local username="${REPLY}"
  read_required_nickname "请输入新昵称（1–32 个字符）："
  local nickname="${REPLY}"
  printf '\n确认把账号 %s%s%s 的昵称改为 %s%s%s？[y/N] ' "${yellow}" "${username}" "${reset}" "${green}" "${nickname}" "${reset}"
  IFS= read -r confirm
  if [[ ! "${confirm}" =~ ^[Yy]$ ]]; then printf '%s已取消本次修改。%s\n' "${yellow}" "${reset}"; pause; return; fi
  if runuser -u lan-chat -- "${binary}" user set-nickname --db "${database}" --username "${username}" --nickname "${nickname}"; then
    printf '\n%s昵称修改成功，当前登录会话保持有效。%s\n' "${green}" "${reset}"
  else
    local status=$?
    printf '\n%s昵称修改失败。%s\n错误码：%d\n' "${red}" "${reset}" "${status}"
  fi
  pause
}

list_users() {
  draw_header
  printf '%s用户列表%s\n\n' "${blue}" "${reset}"
  if ! runuser -u lan-chat -- "${binary}" user list --db "${database}"; then
    local status=$?
    printf '\n%s读取用户列表失败。%s\n错误码：%d\n' "${red}" "${reset}" "${status}"
  fi
  pause
}

delete_user() {
  draw_header
  printf '%s永久删除用户%s\n\n' "${red}" "${reset}"
  printf '%s警告：%s此操作会删除该账号在 LAN Chat 中的：\n' "${red}" "${reset}"
  printf '  • 登录会话、对话和消息\n  • 任务、任务记录和结果\n  • 上传附件及本地任务文件\n  • 个人记忆 MEMORY.md 及全部历史版本\n'
  printf '\n部门 Agent、公共知识库、标书知识库和 OpenClaw 配置不会被删除。\n'
  printf '删除前会自动创建 SQLite 一致性备份，LAN Chat 将短暂停止。\n\n'
  printf '%s当前用户列表：%s\n\n' "${blue}" "${reset}"
  if ! runuser -u lan-chat -- "${binary}" user list --db "${database}"; then printf '\n%s读取用户列表失败，已取消删除。%s\n' "${red}" "${reset}"; pause; return; fi
  printf '\n'
  read_required_username "请输入要永久删除的账号："
  local username="${REPLY}"
  printf '\n请再次完整输入账号 %s%s%s 进行确认：\n> ' "${red}" "${username}" "${reset}"
  local typed_username=""
  IFS= read -r typed_username
  typed_username="${typed_username,,}"
  if [[ "${typed_username}" != "${username}" ]]; then printf '%s两次账号不一致，已取消删除。%s\n' "${yellow}" "${reset}"; pause; return; fi
  printf '\n确认永久删除 %s%s%s？删除后只能通过备份人工恢复。[y/N] ' "${red}" "${username}" "${reset}"
  local confirm=""
  IFS= read -r confirm
  if [[ ! "${confirm}" =~ ^[Yy]$ ]]; then printf '%s已取消本次删除。%s\n' "${yellow}" "${reset}"; pause; return; fi
  local stamp=""
  stamp="$(date +%Y%m%d-%H%M%S)"
  local backup="${backup_root}/user-delete-${username}-${stamp}"
  install -d -o root -g root -m 0700 "${backup}"
  if ! "${binary}" db backup --db "${database}" --output "${backup}/lan-chat-schema-v7.sqlite"; then
    printf '%s删除前数据库备份失败，未执行删除。%s\n' "${red}" "${reset}"; pause; return
  fi
  runuser -u lan-chat -- "${binary}" user list --db "${database}" > "${backup}/user-list-before-delete.txt"
  sha256sum "${backup}/lan-chat-schema-v7.sqlite" "${backup}/user-list-before-delete.txt" > "${backup}/SHA256SUMS"
  printf '\n%s备份已完成，正在短暂停止 LAN Chat 并删除账号…%s\n' "${yellow}" "${reset}"
  systemctl stop lan-chat.service
  lan_chat_stopped=1
  local delete_status=0
  runuser -u lan-chat -- "${binary}" user delete --db "${database}" --storage-root "${storage_root}" --username "${username}" --confirm-username "${typed_username}" || delete_status=$?
  systemctl start lan-chat.service
  lan_chat_stopped=0
  if [[ "${delete_status}" -eq 0 ]] && systemctl is-active --quiet lan-chat.service; then
    printf '\n%s账号已永久删除，LAN Chat 服务已恢复。%s\n删除前备份：%s\n' "${green}" "${reset}" "${backup}"
  else
    printf '\n%s删除未完整成功，请勿重复操作。LAN Chat 服务已尝试恢复。%s\n请保留并检查备份：%s\n错误码：%d\n' "${red}" "${reset}" "${backup}" "${delete_status}"
  fi
  pause
}

if [[ "${1:-}" == "--check" ]]; then
  test -x "${binary}"
  test -f "${database}"
  test -d "${storage_root}"
  test -d "${backup_root}"
  for required_command in date install runuser sha256sum systemctl; do command -v "${required_command}" >/dev/null; done
  printf '账号管理界面依赖检查：ok\n'
  exit 0
fi

if [[ ! -t 0 || ! -t 1 ]]; then printf '必须在交互式 Linux 终端中运行。\n' >&2; exit 1; fi
if [[ "$(id -u)" -ne 0 ]]; then printf '请使用 sudo 运行：\n  sudo %q\n' "$0" >&2; exit 1; fi
if [[ ! -x "${binary}" ]]; then printf '找不到 LAN Chat 可执行文件：%s\n' "${binary}" >&2; exit 1; fi
if [[ ! -f "${database}" ]]; then printf '找不到 LAN Chat 数据库：%s\n' "${database}" >&2; exit 1; fi
if ! command -v runuser >/dev/null; then printf '系统缺少 runuser，无法安全切换到 lan-chat 用户。\n' >&2; exit 1; fi
if ! systemctl is-active --quiet lan-chat.service; then printf 'LAN Chat 服务当前不是 active，拒绝进入账号管理界面。\n' >&2; exit 1; fi

while true; do
  draw_header
  printf '请选择操作：\n\n'
  printf '  %s1%s  新建用户\n' "${blue}" "${reset}"
  printf '  %s2%s  修改账号和密码\n' "${blue}" "${reset}"
  printf '  %s3%s  修改用户昵称\n' "${blue}" "${reset}"
  printf '  %s4%s  用户列表\n' "${blue}" "${reset}"
  printf '  %s5%s  永久删除用户\n' "${red}" "${reset}"
  printf '  %s0%s  退出\n\n' "${dim}" "${reset}"
  printf '> '
  IFS= read -r choice
  case "${choice}" in
    1) create_user ;;
    2) modify_user ;;
    3) modify_nickname ;;
    4) list_users ;;
    5) delete_user ;;
    0) break ;;
    *) printf '\n%s请输入 0、1、2、3、4 或 5。%s\n' "${red}" "${reset}"; pause ;;
  esac
done

printf '\n已退出 LAN Chat 账号管理界面。\n'
