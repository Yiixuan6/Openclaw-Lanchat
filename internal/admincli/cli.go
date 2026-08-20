package admincli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"lan-chat/internal/account"
	"lan-chat/internal/attachment"
	"lan-chat/internal/auth"
	"lan-chat/internal/store"
)

func Run(args []string, stdout, stderr io.Writer) error {
	if len(args) < 2 {
		return usageError()
	}
	switch args[0] {
	case "user":
		return runUser(args[1], args[2:], stdout, stderr)
	case "audit":
		if args[1] != "list" {
			return usageError()
		}
		return runAuditList(args[2:], stdout, stderr)
	case "db":
		return runDatabase(args[1], args[2:], stdout, stderr)
	default:
		return usageError()
	}
}

func runDatabase(action string, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("db "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	databasePath := flags.String("db", defaultDatabasePath(), "SQLite 数据库路径")
	output := flags.String("output", "", "备份输出路径")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("存在无法识别的参数")
	}
	ctx := context.Background()
	dataStore, err := store.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer dataStore.Close()
	switch action {
	case "check":
		if err := dataStore.QuickCheck(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "数据库检查：ok")
	case "backup":
		if *output == "" {
			return errors.New("必须提供 --output，且目标文件不能已存在")
		}
		if err := dataStore.Backup(ctx, *output); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "数据库备份已创建：%s\n", *output)
	default:
		return usageError()
	}
	return nil
}

func runUser(action string, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("user "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	databasePath := flags.String("db", defaultDatabasePath(), "SQLite 数据库路径")
	username := flags.String("username", "", "用户名")
	nickname := flags.String("nickname", "", "用户昵称")
	newUsername := flags.String("new-username", "", "新用户名")
	confirmUsername := flags.String("confirm-username", "", "删除确认用户名")
	department := flags.String("department", "", "部门模式：technology、business 或 market")
	storageRoot := flags.String("storage-root", "", "用户文件存储根目录（删除用户时使用）")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("存在无法识别的参数")
	}
	if action != "count" && action != "list" && *username == "" {
		return errors.New("必须提供 --username")
	}
	if action == "update" && *newUsername == "" {
		return errors.New("必须提供 --new-username")
	}
	if action == "delete" && *confirmUsername == "" {
		return errors.New("删除用户必须提供 --confirm-username")
	}
	if (action == "add" || action == "set-nickname") && strings.TrimSpace(*nickname) == "" {
		return errors.New("必须提供 --nickname（1-32 个字符）")
	}
	if (action == "add" || action == "set-department") && *department == "" {
		return errors.New("必须提供 --department（technology、business 或 market）")
	}

	ctx := context.Background()
	dataStore, err := store.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer dataStore.Close()
	now := time.Now().UTC()

	switch action {
	case "add":
		password, err := promptNewPassword(stdout)
		if err != nil {
			return err
		}
		service, err := account.NewService(dataStore, store.DefaultSessionPolicy())
		if err != nil {
			return err
		}
		user, err := service.CreateUserForDepartmentWithNickname(ctx, *username, *nickname, password, *department, now)
		if err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{OccurredAt: now, EventType: "admin.user.create", Outcome: "success", ResourceID: user.ID})
		fmt.Fprintf(stdout, "用户已创建：%s（账号：%s，ID：%s），部门：%s\n", user.Nickname, user.Username, user.ID, user.Department)
	case "update":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		normalizedUsername, err := store.NormalizeUsername(*newUsername)
		if err != nil {
			return err
		}
		password, err := promptNewPassword(stdout)
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			return err
		}
		if err := dataStore.UpdateUserCredentials(ctx, credentials.ID, normalizedUsername, hash, now); err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{
			OccurredAt: now, EventType: "admin.user.update_credentials", Outcome: "success",
			ResourceID: credentials.ID, Details: "username=" + credentials.Username + "->" + normalizedUsername,
		})
		fmt.Fprintf(
			stdout,
			"用户已修改：%s -> %s；原有数据已保留，旧登录会话已撤销。\n",
			credentials.Username,
			normalizedUsername,
		)
	case "list":
		users, err := dataStore.ListUsers(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			fmt.Fprintln(stdout, "暂无用户。")
			break
		}
		writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(writer, "序号\t昵称\t账号\t部门\t状态\t创建时间")
		for index, user := range users {
			status := "正常"
			if user.Disabled {
				status = "停用"
			}
			fmt.Fprintf(
				writer,
				"%d\t%s\t%s\t%s\t%s\t%s\n",
				index+1,
				user.Nickname,
				user.Username,
				departmentDisplayName(user.Department),
				status,
				user.CreatedAt.Local().Format(time.DateTime),
			)
		}
		return writer.Flush()
	case "set-nickname":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		normalized, err := store.NormalizeNickname(*nickname)
		if err != nil {
			return err
		}
		if err := dataStore.SetUserNickname(ctx, credentials.ID, normalized, now); err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{
			OccurredAt: now, EventType: "admin.user.set_nickname", Outcome: "success",
			ResourceID: credentials.ID, Details: "username=" + credentials.Username,
		})
		fmt.Fprintf(stdout, "用户昵称已更新：%s（账号：%s）；当前登录会话保持有效。\n", normalized, credentials.Username)
	case "delete":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		normalizedConfirmation, err := store.NormalizeUsername(*confirmUsername)
		if err != nil || normalizedConfirmation != credentials.Username {
			return errors.New("删除确认账号与目标账号不一致")
		}
		resolvedStorageRoot := strings.TrimSpace(*storageRoot)
		if resolvedStorageRoot == "" {
			resolvedStorageRoot = strings.TrimSpace(os.Getenv("LAN_CHAT_STORAGE_ROOT"))
		}
		if resolvedStorageRoot == "" {
			resolvedStorageRoot = filepath.Dir(*databasePath)
		}
		fileManager, err := attachment.NewManager(resolvedStorageRoot, attachment.DefaultLimits())
		if err != nil {
			return fmt.Errorf("打开用户文件存储: %w", err)
		}
		if err := dataStore.DeleteUser(ctx, credentials.ID); err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{
			OccurredAt: now, EventType: "admin.user.delete", Outcome: "success",
			ResourceID: credentials.ID, Details: "username=" + credentials.Username,
		})
		if err := fileManager.RemoveUserTree(credentials.ID); err != nil {
			return fmt.Errorf("用户数据库记录已删除，但本地文件清理失败，请使用删除前备份检查: %w", err)
		}
		fmt.Fprintf(
			stdout,
			"用户已永久删除：%s；登录会话、对话、任务、关联记录及本地用户文件已清理。\n",
			credentials.Username,
		)
	case "set-department":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		normalized, err := store.NormalizeDepartment(*department)
		if err != nil {
			return err
		}
		if err := dataStore.SetUserDepartment(ctx, credentials.ID, normalized, now); err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{
			OccurredAt: now, EventType: "admin.user.set_department", Outcome: "success",
			ResourceID: credentials.ID, Details: "department=" + normalized,
		})
		fmt.Fprintf(stdout, "用户部门已更新，旧会话已撤销：%s -> %s\n", credentials.Username, normalized)
	case "disable", "enable":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		disabled := action == "disable"
		if err := dataStore.SetUserDisabled(ctx, credentials.ID, disabled, now); err != nil {
			return err
		}
		eventType := "admin.user.enable"
		state := "启用"
		if disabled {
			eventType = "admin.user.disable"
			state = "停用"
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{OccurredAt: now, EventType: eventType, Outcome: "success", ResourceID: credentials.ID})
		fmt.Fprintf(stdout, "用户已%s：%s\n", state, credentials.Username)
	case "reset-password":
		credentials, err := dataStore.UserCredentialsByUsername(ctx, *username)
		if err != nil {
			return err
		}
		password, err := promptNewPassword(stdout)
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			return err
		}
		if err := dataStore.ChangePasswordHash(ctx, credentials.ID, hash, now); err != nil {
			return err
		}
		_ = dataStore.AppendAudit(ctx, store.AuditEvent{OccurredAt: now, EventType: "admin.user.reset_password", Outcome: "success", ResourceID: credentials.ID})
		fmt.Fprintf(stdout, "密码已重置，旧会话已撤销：%s\n", credentials.Username)
	case "count":
		count, err := dataStore.UserCount(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "用户数量：%d\n", count)
	default:
		return usageError()
	}
	return nil
}

func runAuditList(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("audit list", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databasePath := flags.String("db", defaultDatabasePath(), "SQLite 数据库路径")
	limit := flags.Int("limit", 50, "最多显示条数（1-500）")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("存在无法识别的参数")
	}
	ctx := context.Background()
	dataStore, err := store.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer dataStore.Close()
	events, err := dataStore.RecentAudit(ctx, *limit)
	if err != nil {
		return err
	}
	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "时间\t事件\t结果\t用户ID\t资源ID\tIP\t错误码")
	for _, event := range events {
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			event.OccurredAt.Local().Format(time.DateTime),
			event.EventType,
			event.Outcome,
			event.ActorUserID,
			event.ResourceID,
			event.ClientIP,
			event.ErrorCode,
		)
	}
	return writer.Flush()
}

func promptNewPassword(output io.Writer) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("密码操作必须在交互式终端运行")
	}
	fmt.Fprintf(output, "请输入新密码（至少 %d 个字符）：", auth.MinPasswordRunes)
	first, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(output)
	if err != nil {
		return "", fmt.Errorf("读取密码: %w", err)
	}
	fmt.Fprint(output, "请再次输入新密码：")
	second, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(output)
	if err != nil {
		return "", fmt.Errorf("读取确认密码: %w", err)
	}
	if subtleStringCompare(string(first), string(second)) == false {
		return "", errors.New("两次输入的密码不一致")
	}
	password := string(first)
	clear(first)
	clear(second)
	if err := auth.ValidatePassword(password); err != nil {
		return "", err
	}
	return password, nil
}

func subtleStringCompare(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	var difference byte
	for index := range len(left) {
		difference |= left[index] ^ right[index]
	}
	return difference == 0
}

func defaultDatabasePath() string {
	if value := os.Getenv("LAN_CHAT_DB_PATH"); value != "" {
		return value
	}
	return "data/lan-chat.sqlite"
}

func departmentDisplayName(department string) string {
	switch department {
	case store.DepartmentTechnology:
		return "技术部门"
	case store.DepartmentBusiness:
		return "办公部门"
	case store.DepartmentMarket:
		return "市场部门"
	default:
		return department
	}
}

func usageError() error {
	return errors.New(`用法：
  lan-chat user add --db PATH --username NAME --nickname DISPLAY_NAME --department technology|business|market
  lan-chat user update --db PATH --username OLD_NAME --new-username NEW_NAME
  lan-chat user set-nickname --db PATH --username NAME --nickname DISPLAY_NAME
  lan-chat user list --db PATH
  lan-chat user delete --db PATH --storage-root PATH --username NAME --confirm-username NAME
  lan-chat user set-department --db PATH --username NAME --department technology|business|market
  lan-chat user disable --db PATH --username NAME
  lan-chat user enable --db PATH --username NAME
  lan-chat user reset-password --db PATH --username NAME
  lan-chat user count --db PATH
  lan-chat audit list --db PATH --limit 50
  lan-chat db check --db PATH
  lan-chat db backup --db PATH --output BACKUP_PATH`)
}
