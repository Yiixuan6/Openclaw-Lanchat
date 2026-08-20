package httpapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	toolboxRequestHeader  = "X-Toolbox-Request"
	maxToolboxUploadBytes = int64(50 * 1024 * 1024)
	maxToolboxOutputBytes = int64(100 * 1024 * 1024)
	toolboxRateWindow     = time.Minute
	toolboxRateLimit      = 20
)

type Toolbox interface {
	Health(context.Context) error
	Convert(context.Context, string, string, int64, io.Reader) (*http.Response, error)
}

type toolboxRequestLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func newToolboxRequestLimiter() *toolboxRequestLimiter {
	return &toolboxRequestLimiter{entries: make(map[string][]time.Time)}
}

func (limiter *toolboxRequestLimiter) allow(ip string, now time.Time) (bool, time.Duration) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	cutoff := now.Add(-toolboxRateWindow)
	history := limiter.entries[ip]
	firstValid := 0
	for firstValid < len(history) && history[firstValid].Before(cutoff) {
		firstValid++
	}
	history = history[firstValid:]
	if len(history) >= toolboxRateLimit {
		retryAfter := history[0].Add(toolboxRateWindow).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		limiter.entries[ip] = history
		return false, retryAfter
	}
	limiter.entries[ip] = append(history, now)
	return true, 0
}

func (server *Server) handleToolboxHealth(writer http.ResponseWriter, request *http.Request) {
	if server.toolbox == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	if err := server.toolbox.Health(ctx); err != nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
}

func (server *Server) handleToolboxConversion(operation string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if server.toolbox == nil {
			writeError(writer, http.StatusServiceUnavailable, "toolbox_unavailable", "文档转换服务暂时不可用")
			return
		}
		if request.Header.Get(toolboxRequestHeader) != "1" {
			writeError(writer, http.StatusForbidden, "toolbox_header_required", "请求来源无效")
			return
		}
		if err := validateSameOrigin(request); err != nil {
			writeError(writer, http.StatusForbidden, "origin_rejected", "请求来源无效")
			return
		}
		mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" {
			writeError(writer, http.StatusUnsupportedMediaType, "multipart_required", "必须使用文件上传格式")
			return
		}
		if request.ContentLength > maxToolboxUploadBytes {
			writeError(writer, http.StatusRequestEntityTooLarge, "file_too_large", "上传内容超过 50 MiB")
			return
		}
		if allowed, retryAfter := server.toolboxLimiter.allow(clientIP(request), server.now()); !allowed {
			writer.Header().Set("Retry-After", strconv.Itoa(max(1, int(retryAfter.Round(time.Second)/time.Second))))
			writeError(writer, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后再试")
			return
		}
		select {
		case server.toolboxSlots <- struct{}{}:
			defer func() { <-server.toolboxSlots }()
		default:
			writer.Header().Set("Retry-After", "5")
			writeError(writer, http.StatusTooManyRequests, "toolbox_busy", "转换任务较多，请稍后再试")
			return
		}

		request.Body = http.MaxBytesReader(writer, request.Body, maxToolboxUploadBytes)
		ctx, cancel := context.WithTimeout(request.Context(), 5*time.Minute)
		defer cancel()
		response, err := server.toolbox.Convert(
			ctx,
			operation,
			request.Header.Get("Content-Type"),
			request.ContentLength,
			request.Body,
		)
		if err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) || strings.Contains(err.Error(), "request body too large") {
				writeError(writer, http.StatusRequestEntityTooLarge, "file_too_large", "上传内容超过 50 MiB")
				return
			}
			server.logger.Warn("public toolbox conversion failed", "operation", operation, "error", err)
			writeError(writer, http.StatusBadGateway, "toolbox_failed", "文档转换失败")
			return
		}
		defer response.Body.Close()

		for _, headerName := range []string{"Content-Type", "Content-Disposition"} {
			if value := response.Header.Get(headerName); value != "" {
				writer.Header().Set(headerName, value)
			}
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Toolbox-Operation", operation)
		if response.ContentLength > maxToolboxOutputBytes {
			writeError(writer, http.StatusBadGateway, "toolbox_output_too_large", "转换结果超过大小限制")
			return
		}
		writer.WriteHeader(response.StatusCode)
		if _, err := io.Copy(writer, io.LimitReader(response.Body, maxToolboxOutputBytes)); err != nil {
			server.logger.Warn("stream public toolbox response", "operation", operation, "error", err)
		}
	}
}
