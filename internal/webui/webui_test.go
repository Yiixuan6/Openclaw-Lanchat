package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerSeparatesAPIAndSPAFallback(t *testing.T) {
	api := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusTeapot)
		_, _ = writer.Write([]byte(`{"api":true}`))
	})
	handler, err := Handler(api)
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}

	apiRecorder := httptest.NewRecorder()
	handler.ServeHTTP(apiRecorder, httptest.NewRequest(http.MethodGet, "/api/missing", nil))
	if apiRecorder.Code != http.StatusTeapot || !strings.Contains(apiRecorder.Body.String(), `"api":true`) {
		t.Fatalf("API request fell through to SPA: %d %s", apiRecorder.Code, apiRecorder.Body.String())
	}

	spaRecorder := httptest.NewRecorder()
	handler.ServeHTTP(spaRecorder, httptest.NewRequest(http.MethodGet, "/conversation/example", nil))
	if spaRecorder.Code != http.StatusOK || !strings.Contains(spaRecorder.Body.String(), "智联 Agent") {
		t.Fatalf("SPA fallback failed: %d %s", spaRecorder.Code, spaRecorder.Body.String())
	}

	toolboxRecorder := httptest.NewRecorder()
	handler.ServeHTTP(toolboxRecorder, httptest.NewRequest(http.MethodGet, "/tools/pdf/", nil))
	if toolboxRecorder.Code != http.StatusOK || !strings.Contains(toolboxRecorder.Body.String(), "文档工具") {
		t.Fatalf("toolbox entry failed: %d %s", toolboxRecorder.Code, toolboxRecorder.Body.String())
	}
}

func TestEmbeddedUIContainsUnifiedSidebarNavigation(t *testing.T) {
	index, err := fs.ReadFile(embedded, "dist/index.html")
	if err != nil {
		t.Fatalf("read embedded index: %v", err)
	}

	const scriptMarker = `src="/assets/`
	start := strings.Index(string(index), scriptMarker)
	if start < 0 {
		t.Fatalf("embedded index has no application script: %s", index)
	}
	start += len(`src="`)
	end := strings.Index(string(index[start:]), `"`)
	if end < 0 {
		t.Fatalf("embedded index has an invalid application script reference: %s", index)
	}
	scriptPath := "dist/" + strings.TrimPrefix(string(index[start:start+end]), "/")
	bundle, err := fs.ReadFile(embedded, scriptPath)
	if err != nil {
		t.Fatalf("read embedded application script %q: %v", scriptPath, err)
	}

	for _, label := range []string{"智联 Agent", "部门智能 AGENT", "新建对话或任务", "对话记录", "任务记录"} {
		if !strings.Contains(string(bundle), label) {
			t.Errorf("embedded application script is missing sidebar label %q", label)
		}
	}
}

func TestEmbeddedToolboxHasNoInternetOrURLConversionEntry(t *testing.T) {
	legacy, err := fs.ReadFile(embedded, "dist/toolbox-legacy/index.html")
	if err != nil {
		t.Fatalf("read embedded toolbox source: %v", err)
	}
	source := string(legacy)
	for _, forbidden := range []string{
		"fonts.googleapis.com",
		"fonts.gstatic.com",
		"/heartbeat",
		"md-url-input",
		"/api/convert/url",
	} {
		if strings.Contains(source, forbidden) {
			t.Errorf("embedded toolbox still contains forbidden feature %q", forbidden)
		}
	}
}
