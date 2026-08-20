package httpapi

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeToolbox struct {
	mu        sync.Mutex
	healthErr error
	calls     []string
}

func (toolbox *fakeToolbox) Health(context.Context) error {
	return toolbox.healthErr
}

func (toolbox *fakeToolbox) Convert(
	_ context.Context,
	operation string,
	_ string,
	_ int64,
	body io.Reader,
) (*http.Response, error) {
	_, _ = io.Copy(io.Discard, body)
	toolbox.mu.Lock()
	toolbox.calls = append(toolbox.calls, operation)
	toolbox.mu.Unlock()

	contentType := "application/json"
	responseBody := `{"success":true,"markdown":"# 测试","title":"测试","source_type":"txt"}`
	if operation != "file-to-markdown" {
		contentType = "application/octet-stream"
		responseBody = "converted"
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{contentType}},
		Body:          io.NopCloser(strings.NewReader(responseBody)),
		ContentLength: int64(len(responseBody)),
	}, nil
}

func TestPublicToolboxWorksWithoutSessionButRequiresBrowserGuards(t *testing.T) {
	api := newTestAPI(t)
	client := api.newBrowser(t)

	response := api.toolboxUpload(t, client, "/api/public/tools/convert/file-to-markdown", true, true, 0)
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"success":true`) {
		t.Fatalf("valid public conversion status=%d body=%s", response.StatusCode, body)
	}

	for _, test := range []struct {
		name   string
		origin bool
		header bool
	}{
		{name: "missing origin", origin: false, header: true},
		{name: "missing toolbox header", origin: true, header: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := api.toolboxUpload(t, client, "/api/public/tools/convert/file-to-markdown", test.origin, test.header, 0)
			defer response.Body.Close()
			if response.StatusCode != http.StatusForbidden {
				body, _ := io.ReadAll(response.Body)
				t.Fatalf("status=%d body=%s", response.StatusCode, body)
			}
		})
	}

	crossOriginBody := &bytes.Buffer{}
	crossOriginForm := multipart.NewWriter(crossOriginBody)
	part, err := crossOriginForm.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatalf("create cross-origin multipart file: %v", err)
	}
	if _, err := part.Write([]byte("test")); err != nil {
		t.Fatalf("write cross-origin multipart file: %v", err)
	}
	if err := crossOriginForm.Close(); err != nil {
		t.Fatalf("close cross-origin multipart form: %v", err)
	}
	crossOriginRequest, err := http.NewRequest(
		http.MethodPost,
		api.server.URL+"/api/public/tools/convert/file-to-markdown",
		crossOriginBody,
	)
	if err != nil {
		t.Fatalf("create cross-origin request: %v", err)
	}
	crossOriginRequest.Header.Set("Content-Type", crossOriginForm.FormDataContentType())
	crossOriginRequest.Header.Set("Origin", "http://attacker.invalid")
	crossOriginRequest.Header.Set(toolboxRequestHeader, "1")
	crossOriginResponse, err := client.Do(crossOriginRequest)
	if err != nil {
		t.Fatalf("cross-origin request: %v", err)
	}
	defer crossOriginResponse.Body.Close()
	if crossOriginResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin request status=%d", crossOriginResponse.StatusCode)
	}

	protected := api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "no session"}, true, false)
	defer protected.Body.Close()
	if protected.StatusCode != http.StatusUnauthorized {
		t.Fatalf("protected API lost authentication boundary: %d", protected.StatusCode)
	}
}

func TestPublicToolboxRejectsOversizedUpload(t *testing.T) {
	api := newTestAPI(t)
	request := httptest.NewRequest(
		http.MethodPost,
		"http://lan-chat.local/api/public/tools/convert/docx-to-pdf",
		strings.NewReader("small body"),
	)
	request.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	request.Header.Set("Origin", "http://lan-chat.local")
	request.Header.Set(toolboxRequestHeader, "1")
	request.ContentLength = maxToolboxUploadBytes + 1
	recorder := httptest.NewRecorder()
	api.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestToolboxRequestLimiter(t *testing.T) {
	limiter := newToolboxRequestLimiter()
	now := time.Date(2026, 7, 28, 10, 0, 0, 0, time.UTC)
	for index := 0; index < toolboxRateLimit; index++ {
		if allowed, _ := limiter.allow("192.0.2.20", now); !allowed {
			t.Fatalf("request %d unexpectedly rate limited", index+1)
		}
	}
	if allowed, retryAfter := limiter.allow("192.0.2.20", now); allowed || retryAfter <= 0 {
		t.Fatalf("request beyond limit allowed=%v retry=%s", allowed, retryAfter)
	}
	if allowed, _ := limiter.allow("192.0.2.21", now); !allowed {
		t.Fatal("one client IP rate limited another client")
	}
}

func (api *testAPI) toolboxUpload(
	t *testing.T,
	client *http.Client,
	path string,
	origin bool,
	header bool,
	contentLengthOverride int64,
) *http.Response {
	t.Helper()
	body := &bytes.Buffer{}
	form := multipart.NewWriter(body)
	part, err := form.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write([]byte("test content")); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := form.Close(); err != nil {
		t.Fatalf("close multipart form: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, api.server.URL+path, body)
	if err != nil {
		t.Fatalf("new toolbox request: %v", err)
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
	if origin {
		request.Header.Set("Origin", api.server.URL)
	}
	if header {
		request.Header.Set(toolboxRequestHeader, "1")
	}
	if contentLengthOverride > 0 {
		request.ContentLength = contentLengthOverride
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("toolbox request: %v", err)
	}
	return response
}
