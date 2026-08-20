package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lan-chat/internal/account"
	"lan-chat/internal/admincli"
	"lan-chat/internal/attachment"
	"lan-chat/internal/httpapi"
	"lan-chat/internal/memory"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
	"lan-chat/internal/taskrunner"
	"lan-chat/internal/toolbox"
	"lan-chat/internal/webui"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "user" || args[0] == "audit" || args[0] == "db") {
		if err := admincli.Run(args, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "错误：", err)
			os.Exit(2)
		}
		return
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if err := runServer(args, logger); err != nil {
		logger.Error("lan-chat stopped", "error", err)
		os.Exit(1)
	}
}

func runServer(args []string, logger *slog.Logger) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	listen := flags.String("listen", envOrDefault("LAN_CHAT_LISTEN", "127.0.0.1:3000"), "HTTP 监听地址")
	databasePath := flags.String("db", envOrDefault("LAN_CHAT_DB_PATH", "data/lan-chat.sqlite"), "SQLite 数据库路径")
	storageRoot := flags.String("storage-root", envOrDefault("LAN_CHAT_STORAGE_ROOT", ""), "用户文件存储根目录（默认使用数据库目录）")
	gatewayURL := flags.String("gateway-url", envOrDefault("OPENCLAW_GATEWAY_URL", openclaw.DefaultBaseURL), "OpenClaw loopback 地址")
	cookieSecureDefault, err := envBool("LAN_CHAT_COOKIE_SECURE", false)
	if err != nil {
		return err
	}
	cookieSecure := flags.Bool("cookie-secure", cookieSecureDefault, "仅通过 HTTPS 发送 Cookie")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("存在无法识别的 serve 参数")
	}
	token := os.Getenv("OPENCLAW_GATEWAY_TOKEN")
	if token == "" {
		return errors.New("缺少 OPENCLAW_GATEWAY_TOKEN 环境变量")
	}
	attachmentLimits := attachment.DefaultLimits()
	if attachmentLimits.MaxUploadBytes, err = envInt64("LAN_CHAT_MAX_UPLOAD_BYTES", attachmentLimits.MaxUploadBytes); err != nil {
		return err
	}
	if attachmentLimits.MaxMessageUploadBytes, err = envInt64("LAN_CHAT_MAX_MESSAGE_UPLOAD_BYTES", attachmentLimits.MaxMessageUploadBytes); err != nil {
		return err
	}
	if attachmentLimits.UserQuotaBytes, err = envInt64("LAN_CHAT_USER_STORAGE_QUOTA_BYTES", attachmentLimits.UserQuotaBytes); err != nil {
		return err
	}
	if attachmentLimits.ZipMaxExpandedBytes, err = envInt64("LAN_CHAT_ZIP_MAX_EXPANDED_BYTES", attachmentLimits.ZipMaxExpandedBytes); err != nil {
		return err
	}
	zipEntries, err := envInt64("LAN_CHAT_ZIP_MAX_ENTRIES", int64(attachmentLimits.ZipMaxEntries))
	if err != nil {
		return err
	}
	zipDepth, err := envInt64("LAN_CHAT_ZIP_MAX_DEPTH", int64(attachmentLimits.ZipMaxDepth))
	if err != nil {
		return err
	}
	attachmentLimits.ZipMaxEntries = int(zipEntries)
	attachmentLimits.ZipMaxDepth = int(zipDepth)
	tasksEnabled, err := envBool("LAN_CHAT_TASKS_ENABLED", true)
	if err != nil {
		return err
	}
	if !tasksEnabled {
		return errors.New("this V3 build requires LAN_CHAT_TASKS_ENABLED=true")
	}
	taskGlobalConcurrency, err := envInt64("LAN_CHAT_TASK_GLOBAL_CONCURRENCY", 1)
	if err != nil {
		return err
	}
	taskUserConcurrency, err := envInt64("LAN_CHAT_TASK_USER_CONCURRENCY", 1)
	if err != nil {
		return err
	}
	if taskGlobalConcurrency != 1 || taskUserConcurrency != 1 {
		return errors.New("V3 currently requires task concurrency to equal 1")
	}
	taskTimeoutSeconds, err := envInt64("LAN_CHAT_TASK_TIMEOUT_SECONDS", 3600)
	if err != nil || taskTimeoutSeconds < 60 {
		return errors.New("LAN_CHAT_TASK_TIMEOUT_SECONDS must be at least 60")
	}
	taskRetentionHours, err := envInt64("LAN_CHAT_TASK_TEMP_RETENTION_HOURS", 24)
	if err != nil || taskRetentionHours < 1 {
		return errors.New("LAN_CHAT_TASK_TEMP_RETENTION_HOURS must be at least 1")
	}
	databaseDirectory := filepath.Dir(*databasePath)
	if strings.TrimSpace(*storageRoot) == "" {
		*storageRoot = databaseDirectory
	}
	exchangeRoot := envOrDefault("LAN_CHAT_TASK_EXCHANGE_ROOT", filepath.Join(*storageRoot, "exchange"))
	if err := os.MkdirAll(databaseDirectory, 0o700); err != nil {
		return fmt.Errorf("创建数据库目录: %w", err)
	}
	ctx := context.Background()
	dataStore, err := store.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer dataStore.Close()
	attachmentManager, err := attachment.NewManager(*storageRoot, attachmentLimits)
	if err != nil {
		return err
	}
	docConversionTimeoutSeconds, err := envInt64("LAN_CHAT_DOC_CONVERSION_TIMEOUT_SECONDS", 120)
	if err != nil || docConversionTimeoutSeconds < 10 || docConversionTimeoutSeconds > 600 {
		return errors.New("LAN_CHAT_DOC_CONVERSION_TIMEOUT_SECONDS must be between 10 and 600")
	}
	docConverter, err := attachment.NewLibreOfficeDOCConverter(
		envOrDefault("LAN_CHAT_DOC_CONVERTER", "/usr/bin/soffice"),
		time.Duration(docConversionTimeoutSeconds)*time.Second,
	)
	if err != nil {
		return err
	}
	attachmentManager.SetDOCConverter(docConverter)
	if recovered, err := dataStore.RecoverInterruptedMessages(ctx); err != nil {
		return err
	} else if recovered > 0 {
		logger.Warn("recovered interrupted assistant messages", "count", recovered)
	}

	accounts, err := account.NewService(dataStore, store.DefaultSessionPolicy())
	if err != nil {
		return err
	}
	gateway, err := openclaw.NewClient(openclaw.Config{BaseURL: *gatewayURL, Token: token})
	if err != nil {
		return err
	}
	memoryFiles, err := memory.NewFiles(*storageRoot)
	if err != nil {
		return err
	}
	accountMemory, err := memory.New(memory.Config{
		Store: dataStore, Files: memoryFiles, Gateway: gateway, Logger: logger,
	})
	if err != nil {
		return err
	}
	tasks, err := taskrunner.New(taskrunner.Config{
		Store: dataStore, Files: attachmentManager, Gateway: gateway, Memory: accountMemory,
		ExchangeRoot:   exchangeRoot,
		TaskTimeout:    time.Duration(taskTimeoutSeconds) * time.Second,
		TempRetention:  time.Duration(taskRetentionHours) * time.Hour,
		UserQuotaBytes: attachmentLimits.UserQuotaBytes, Logger: logger,
	})
	if err != nil {
		return err
	}
	toolboxClient, err := toolbox.NewClient(envOrDefault("LAN_CHAT_TOOLBOX_SOCKET", toolbox.DefaultSocketPath))
	if err != nil {
		return err
	}
	api, err := httpapi.New(httpapi.Config{
		Store: dataStore, Accounts: accounts, Gateway: gateway,
		Attachments: attachmentManager, ExchangeRoot: exchangeRoot, Tasks: tasks, Toolbox: toolboxClient, Memory: accountMemory,
		CookieSecure: *cookieSecure, Logger: logger,
	})
	if err != nil {
		return err
	}
	applicationHandler, err := webui.Handler(api.Handler())
	if err != nil {
		return fmt.Errorf("load embedded web interface: %w", err)
	}
	if err := accountMemory.Start(context.Background()); err != nil {
		return err
	}
	if err := tasks.Start(context.Background()); err != nil {
		closeContext, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelClose()
		_ = accountMemory.Close(closeContext)
		return err
	}

	server := &http.Server{
		Addr:              *listen,
		Handler:           securityHeaders(applicationHandler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	shutdownContext, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	shutdownDone := make(chan struct{})
	go func() {
		<-shutdownContext.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
		}
		if err := tasks.Close(ctx); err != nil {
			logger.Error("task runner shutdown failed", "error", err)
		}
		if err := accountMemory.Close(ctx); err != nil {
			logger.Error("account memory shutdown failed", "error", err)
		}
		close(shutdownDone)
	}()

	logger.Info("lan-chat listening", "address", *listen, "cookie_secure", *cookieSecure)
	err = server.ListenAndServe()
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-shutdownDone
	return nil
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("X-Frame-Options", "DENY")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		contentSecurityPolicy := "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
		if strings.HasPrefix(request.URL.Path, "/tools/pdf") || strings.HasPrefix(request.URL.Path, "/toolbox-legacy/") {
			contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; worker-src 'self' blob:; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
		}
		writer.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(writer, request)
	})
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func envBool(name string, fallback bool) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s 必须是 true 或 false", name)
	}
	return parsed, nil
}

func envInt64(name string, fallback int64) (int64, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("%s 必须是非负整数", name)
	}
	return parsed, nil
}
