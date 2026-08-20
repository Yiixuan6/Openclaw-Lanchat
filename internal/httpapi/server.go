package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lan-chat/internal/account"
	"lan-chat/internal/attachment"
	"lan-chat/internal/memory"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

const (
	sessionCookieName = "lan_chat_session"
	csrfCookieName    = "lan_chat_csrf"
	csrfHeaderName    = "X-CSRF-Token"
	maxJSONBodyBytes  = 70 * 1024
)

type Gateway interface {
	Health(context.Context) error
	Stream(context.Context, openclaw.StreamRequest, openclaw.EventHandler) error
}

type TaskRunner interface {
	Wake()
	Cancel(taskID string) bool
	RemoveExchange(taskID string) error
}

type AccountMemory interface {
	Instructions(context.Context, string) (string, error)
	RecordCompletedTurn(context.Context, string, string) error
	Snapshot(context.Context, string) (memory.Snapshot, error)
	Save(context.Context, string, string, int64) (memory.Snapshot, error)
	Clear(context.Context, string, int64) (memory.Snapshot, error)
	SetAutoEnabled(context.Context, string, bool) (memory.Snapshot, error)
	RequestGeneration(context.Context, string) error
	Revisions(string) ([]memory.Revision, error)
	Restore(context.Context, string, string, int64) (memory.Snapshot, error)
}

type Config struct {
	Store        *store.Store
	Accounts     *account.Service
	Gateway      Gateway
	Attachments  *attachment.Manager
	ExchangeRoot string
	Tasks        TaskRunner
	Toolbox      Toolbox
	Memory       AccountMemory
	CookieSecure bool
	Logger       *slog.Logger
	Now          func() time.Time
}

type Server struct {
	store          *store.Store
	accounts       *account.Service
	gateway        Gateway
	attachments    *attachment.Manager
	exchangeRoot   string
	tasks          TaskRunner
	toolbox        Toolbox
	memory         AccountMemory
	cookieSecure   bool
	logger         *slog.Logger
	now            func() time.Time
	limiter        *loginLimiter
	runs           *runRegistry
	uploadMu       sync.Mutex
	toolboxLimiter *toolboxRequestLimiter
	toolboxSlots   chan struct{}
	handler        http.Handler
}

type protectedHandler func(http.ResponseWriter, *http.Request, store.Principal, string)

func New(config Config) (*Server, error) {
	if config.Store == nil || config.Accounts == nil || config.Gateway == nil || config.Attachments == nil || config.Tasks == nil || strings.TrimSpace(config.ExchangeRoot) == "" {
		return nil, errors.New("store, accounts, Gateway, attachment manager, exchange root, and task runner are required")
	}
	exchangeRoot, err := filepath.Abs(config.ExchangeRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve exchange root: %w", err)
	}
	if err := os.MkdirAll(exchangeRoot, 0o770); err != nil {
		return nil, fmt.Errorf("create exchange root: %w", err)
	}
	exchangeInfo, err := os.Lstat(exchangeRoot)
	if err != nil || !exchangeInfo.IsDir() || exchangeInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("exchange root is unsafe")
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	server := &Server{
		store:          config.Store,
		accounts:       config.Accounts,
		gateway:        config.Gateway,
		attachments:    config.Attachments,
		exchangeRoot:   exchangeRoot,
		tasks:          config.Tasks,
		toolbox:        config.Toolbox,
		memory:         config.Memory,
		cookieSecure:   config.CookieSecure,
		logger:         logger,
		now:            now,
		limiter:        newLoginLimiter(),
		runs:           newRunRegistry(),
		toolboxLimiter: newToolboxRequestLimiter(),
		toolboxSlots:   make(chan struct{}, 2),
	}
	server.handler = server.routes()
	return server, nil
}

func (server *Server) Handler() http.Handler {
	return server.handler
}

func (server *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", server.handleHealth)
	mux.HandleFunc("GET /api/public/tools/health", server.handleToolboxHealth)
	mux.HandleFunc("POST /api/public/tools/convert/doc-to-docx", server.handleToolboxConversion("doc-to-docx"))
	mux.HandleFunc("POST /api/public/tools/convert/docx-to-pdf", server.handleToolboxConversion("docx-to-pdf"))
	mux.HandleFunc("POST /api/public/tools/convert/file-to-markdown", server.handleToolboxConversion("file-to-markdown"))
	mux.HandleFunc("POST /api/auth/login", server.handleLogin)
	mux.Handle("GET /api/auth/session", server.requireAuth(false, server.handleSession))
	mux.Handle("POST /api/auth/logout", server.requireAuth(true, server.handleLogout))
	mux.Handle("GET /api/settings/profile", server.requireAuth(false, server.handleGetProfile))
	mux.Handle("PATCH /api/settings/profile", server.requireAuth(true, server.handleUpdateProfile))
	mux.Handle("GET /api/settings/memory", server.requireAuth(false, server.handleGetMemory))
	mux.Handle("PUT /api/settings/memory", server.requireAuth(true, server.handleSaveMemory))
	mux.Handle("DELETE /api/settings/memory", server.requireAuth(true, server.handleClearMemory))
	mux.Handle("PATCH /api/settings/memory/auto", server.requireAuth(true, server.handleSetMemoryAuto))
	mux.Handle("POST /api/settings/memory/generate", server.requireAuth(true, server.handleGenerateMemory))
	mux.Handle("GET /api/settings/memory/revisions", server.requireAuth(false, server.handleListMemoryRevisions))
	mux.Handle("POST /api/settings/memory/revisions/{revisionID}/restore", server.requireAuth(true, server.handleRestoreMemoryRevision))
	mux.Handle("GET /api/conversations", server.requireAuth(false, server.handleListConversations))
	mux.Handle("POST /api/conversations", server.requireAuth(true, server.handleCreateConversation))
	mux.Handle("PATCH /api/conversations/{conversationID}", server.requireAuth(true, server.handleRenameConversation))
	mux.Handle("DELETE /api/conversations/{conversationID}", server.requireAuth(true, server.handleDeleteConversation))
	mux.Handle("GET /api/conversations/{conversationID}/messages", server.requireAuth(false, server.handleListMessages))
	mux.Handle("POST /api/conversations/{conversationID}/messages", server.requireAuth(true, server.handleSendMessage))
	mux.Handle("POST /api/conversations/{conversationID}/stop", server.requireAuth(true, server.handleStopGeneration))
	mux.Handle("GET /api/conversations/{conversationID}/attachments", server.requireAuth(false, server.handleListAttachments))
	mux.Handle("POST /api/conversations/{conversationID}/attachments", server.requireAuth(true, server.handleUploadAttachment))
	mux.Handle("GET /api/conversations/{conversationID}/outputs", server.requireAuth(false, server.handleListConversationOutputs))
	mux.Handle("POST /api/conversations/{conversationID}/outputs/download", server.requireAuth(true, server.handleDownloadConversationOutputs))
	mux.Handle("GET /api/conversations/{conversationID}/attachments/{attachmentID}", server.requireAuth(false, server.handleDownloadAttachment))
	mux.Handle("GET /api/conversations/{conversationID}/attachments/{attachmentID}/preview", server.requireAuth(false, server.handlePreviewAttachment))
	mux.Handle("DELETE /api/conversations/{conversationID}/attachments/{attachmentID}", server.requireAuth(true, server.handleDeleteAttachment))
	mux.Handle("GET /api/tasks", server.requireAuth(false, server.handleListTasks))
	mux.Handle("POST /api/tasks", server.requireAuth(true, server.handleCreateTask))
	mux.Handle("GET /api/tasks/{taskID}", server.requireAuth(false, server.handleGetTask))
	mux.Handle("DELETE /api/tasks/{taskID}", server.requireAuth(true, server.handleDeleteTask))
	mux.Handle("POST /api/tasks/{taskID}/inputs", server.requireAuth(true, server.handleUploadTaskInput))
	mux.Handle("GET /api/tasks/{taskID}/inputs/{inputID}/preview", server.requireAuth(false, server.handlePreviewTaskInput))
	mux.Handle("DELETE /api/tasks/{taskID}/inputs/{inputID}", server.requireAuth(true, server.handleDeleteTaskInput))
	mux.Handle("POST /api/tasks/{taskID}/start", server.requireAuth(true, server.handleStartTask))
	mux.Handle("POST /api/tasks/{taskID}/stop", server.requireAuth(true, server.handleStopTask))
	mux.Handle("POST /api/tasks/{taskID}/retry", server.requireAuth(true, server.handleRetryTask))
	mux.Handle("POST /api/tasks/{taskID}/continue", server.requireAuth(true, server.handleContinueTask))
	mux.Handle("GET /api/tasks/{taskID}/outputs/{outputID}", server.requireAuth(false, server.handleDownloadTaskOutput))
	mux.Handle("GET /api/tasks/{taskID}/outputs/{outputID}/preview", server.requireAuth(false, server.handlePreviewTaskOutput))
	mux.Handle("DELETE /api/tasks/{taskID}/outputs/{outputID}", server.requireAuth(true, server.handleDeleteTaskOutput))
	return apiHeaders(mux)
}

func (server *Server) requireAuth(requireCSRF bool, next protectedHandler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		cookie, err := request.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			writeError(writer, http.StatusUnauthorized, "authentication_required", "请先登录")
			return
		}
		principal, err := server.accounts.ResolveSession(request.Context(), cookie.Value, server.now())
		if err != nil {
			server.clearAuthCookies(writer)
			writeError(writer, http.StatusUnauthorized, "session_expired", "登录已过期，请重新登录")
			return
		}
		if requireCSRF {
			if err := validateSameOrigin(request); err != nil {
				writeError(writer, http.StatusForbidden, "origin_rejected", "请求来源无效")
				return
			}
			csrfCookie, cookieErr := request.Cookie(csrfCookieName)
			csrfHeader := request.Header.Get(csrfHeaderName)
			if cookieErr != nil || csrfCookie.Value == "" || csrfHeader == "" ||
				subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(csrfHeader)) != 1 ||
				server.accounts.ValidateCSRF(request.Context(), cookie.Value, csrfHeader) != nil {
				writeError(writer, http.StatusForbidden, "csrf_rejected", "安全令牌无效，请刷新页面后重试")
				return
			}
		}
		next(writer, request, principal, cookie.Value)
	})
}

func (server *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()
	databaseStatus := "ok"
	if err := server.store.Ping(ctx); err != nil {
		databaseStatus = "unavailable"
	}
	gatewayStatus := "ok"
	if err := server.gateway.Health(ctx); err != nil {
		gatewayStatus = "unavailable"
	}
	status := "ok"
	httpStatus := http.StatusOK
	if databaseStatus != "ok" || gatewayStatus != "ok" {
		status = "degraded"
		httpStatus = http.StatusServiceUnavailable
	}
	writeJSON(writer, httpStatus, map[string]any{
		"status": status,
		"services": map[string]string{
			"database": databaseStatus,
			"openclaw": gatewayStatus,
		},
	})
}

func (server *Server) handleLogin(writer http.ResponseWriter, request *http.Request) {
	if err := validateSameOrigin(request); err != nil {
		writeError(writer, http.StatusForbidden, "origin_rejected", "请求来源无效")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	now := server.now()
	ip := clientIP(request)
	if allowed, retryAfter := server.limiter.allow(ip, input.Username, now); !allowed {
		writer.Header().Set("Retry-After", strconv.Itoa(max(1, int(retryAfter.Round(time.Second)/time.Second))))
		server.audit(request.Context(), store.AuditEvent{OccurredAt: now, EventType: "login.rate_limited", Outcome: "failure", ClientIP: ip, ErrorCode: "rate_limited"})
		writeError(writer, http.StatusTooManyRequests, "rate_limited", "登录失败次数过多，请稍后再试")
		return
	}
	result, err := server.accounts.Login(request.Context(), input.Username, input.Password, now)
	if err != nil {
		if !errors.Is(err, account.ErrInvalidCredentials) {
			server.logger.Error("login failed internally", "error", err)
			server.audit(request.Context(), store.AuditEvent{OccurredAt: now, EventType: "login", Outcome: "failure", ClientIP: ip, ErrorCode: "internal_error"})
			writeError(writer, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
			return
		}
		server.limiter.failure(ip, input.Username, now)
		server.audit(request.Context(), store.AuditEvent{OccurredAt: now, EventType: "login", Outcome: "failure", ClientIP: ip, ErrorCode: "invalid_credentials"})
		writeError(writer, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	server.limiter.success(input.Username)
	server.setAuthCookies(writer, result)
	server.audit(request.Context(), store.AuditEvent{OccurredAt: now, ActorUserID: result.User.ID, EventType: "login", Outcome: "success", ClientIP: ip})
	writeJSON(writer, http.StatusOK, map[string]any{"user": publicUser(result.User)})
}

func (server *Server) handleSession(writer http.ResponseWriter, _ *http.Request, principal store.Principal, _ string) {
	writeJSON(writer, http.StatusOK, map[string]any{"user": map[string]string{
		"id": principal.UserID, "username": principal.Username, "nickname": principal.Nickname, "department": principal.Department,
	}})
}

func (server *Server) handleLogout(writer http.ResponseWriter, request *http.Request, principal store.Principal, token string) {
	if err := server.accounts.Logout(request.Context(), token); err != nil {
		server.logger.Error("logout session deletion failed", "error", err)
	}
	server.clearAuthCookies(writer)
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "logout", Outcome: "success", ClientIP: clientIP(request)})
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) setAuthCookies(writer http.ResponseWriter, result account.LoginResult) {
	maxAge := int(result.Session.AbsoluteExpiresAt.Sub(server.now()).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(writer, &http.Cookie{
		Name: sessionCookieName, Value: result.Credentials.Token, Path: "/",
		MaxAge: maxAge, Expires: result.Session.AbsoluteExpiresAt,
		HttpOnly: true, Secure: server.cookieSecure, SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(writer, &http.Cookie{
		Name: csrfCookieName, Value: result.Credentials.CSRFToken, Path: "/",
		MaxAge: maxAge, Expires: result.Session.AbsoluteExpiresAt,
		HttpOnly: false, Secure: server.cookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

func (server *Server) clearAuthCookies(writer http.ResponseWriter) {
	for _, name := range []string{sessionCookieName, csrfCookieName} {
		http.SetCookie(writer, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0),
			HttpOnly: name == sessionCookieName, Secure: server.cookieSecure, SameSite: http.SameSiteStrictMode,
		})
	}
}

func (server *Server) audit(ctx context.Context, event store.AuditEvent) {
	if err := server.store.AppendAudit(ctx, event); err != nil {
		server.logger.Error("audit write failed", "event_type", event.EventType, "error", err)
	}
}

func validateSameOrigin(request *http.Request) error {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return errors.New("Origin header is required")
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("invalid Origin")
	}
	expectedScheme := "http"
	if request.TLS != nil {
		expectedScheme = "https"
	}
	if parsed.Scheme != expectedScheme || !strings.EqualFold(parsed.Host, request.Host) {
		return errors.New("cross-origin request")
	}
	return nil
}

func decodeJSON(writer http.ResponseWriter, request *http.Request, target any) error {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(request.Header.Get("Content-Type"), ";")[0]))
	if mediaType != "application/json" {
		writeError(writer, http.StatusUnsupportedMediaType, "json_required", "请求必须使用 application/json")
		return errors.New("JSON content type required")
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(writer, http.StatusBadRequest, "invalid_json", "请求内容格式错误")
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		writeError(writer, http.StatusBadRequest, "invalid_json", "请求只能包含一个 JSON 对象")
		return errors.New("multiple JSON values")
	} else if !errors.Is(err, io.EOF) {
		writeError(writer, http.StatusBadRequest, "invalid_json", "请求内容格式错误")
		return err
	}
	return nil
}

func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func publicUser(user store.User) map[string]string {
	return map[string]string{"id": user.ID, "username": user.Username, "nickname": user.Nickname, "department": user.Department}
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func writeError(writer http.ResponseWriter, status int, code, message string) {
	writeJSON(writer, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func apiHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(writer, request)
	})
}
