# 智联 Agent V3.3.1 本地候选状态

更新时间：2026-07-29  
状态：本地实现与验证完成，未上传、未部署服务器

## 当前正式版本

服务器当前正式版本仍为 V3.3.0，正式回滚点仍为：

```text
/data/openclaw/lan-chat/backups/lan-chat-before-v3.3.0-YYYYMMDD-HHMMSS
```

本次工作未连接或修改服务器。

## 候选改动

- Linux 账号管理界面增加“新建用户、修改用户、用户列表”主菜单。
- 修改用户通过原账号定位，不要求原密码，可修改用户名和密码。
- 账号更新保持稳定 `user_id`，因此保留历史对话、任务、附件和文件。
- 修改成功后撤销旧登录会话；重复用户名等失败场景执行事务回滚。
- 新增 `user update` 和 `user list` 管理命令。
- schema 保持 v6，不使用数据库迁移。

## 部署边界

V3.3.1 候选只需替换 LAN Chat 二进制和：

```text
/home/lan-chat-admin/lan-chat-account-ui.sh
```

部署脚本会在变更前备份当前 V3.3.0 二进制、现有账号界面和 SQLite 一致性备份；
失败时自动恢复 V3.3.0 二进制及原账号界面。未经用户确认不得上传或执行服务器部署。

## 本地候选产物

```text
暂存压缩包：
outputs/lan-chat-v3.3.1-stage-20260729.zip
SHA256：7b1ab8692a8cf06e4e325aecc344abd87d11a70335ce5295845f10165a1efe4f

Linux 二进制：
SHA256：d72b2483c35959bfd2556116f9ba491ace2cfed5a2a439373219921b93a30a33

账号管理界面：
SHA256：8f41e9e19a74dd1ceee52077a245e07cefb650f4e7f971cdeb367e6fbb1d36aa
```
