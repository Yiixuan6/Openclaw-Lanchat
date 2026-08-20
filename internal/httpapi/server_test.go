package httpapi

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lan-chat/internal/account"
	"lan-chat/internal/attachment"
	"lan-chat/internal/memory"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

const (
	testAlicePassword = "alice correct password phrase"
	testBobPassword   = "bob correct password phrase"
)

type fakeGateway struct {
	healthErr error
	streamErr error
	stream    func(context.Context, openclaw.StreamRequest, openclaw.EventHandler) error
}

type fakeTaskRunner struct{}

func (*fakeTaskRunner) Wake()                       {}
func (*fakeTaskRunner) Cancel(string) bool          { return true }
func (*fakeTaskRunner) RemoveExchange(string) error { return nil }

func (gateway *fakeGateway) Health(context.Context) error {
	return gateway.healthErr
}

func (gateway *fakeGateway) Stream(ctx context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
	if gateway.stream != nil {
		return gateway.stream(ctx, request, handle)
	}
	if gateway.streamErr != nil {
		return gateway.streamErr
	}
	for _, event := range []openclaw.Event{
		{Kind: openclaw.EventCreated, ResponseID: "resp_test"},
		{Kind: openclaw.EventTextDelta, Text: "流式"},
		{Kind: openclaw.EventTextDelta, Text: "回复"},
		{Kind: openclaw.EventCompleted, ResponseID: "resp_test"},
		{Kind: openclaw.EventDone},
	} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := handle(event); err != nil {
			return err
		}
	}
	return nil
}

type testAPI struct {
	server       *httptest.Server
	handler      http.Handler
	store        *store.Store
	accounts     *account.Service
	attachments  *attachment.Manager
	exchangeRoot string
	gateway      *fakeGateway
	toolbox      *fakeToolbox
	memory       *memory.Service
	logs         *bytes.Buffer
	now          time.Time
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 15, 0, 0, 0, time.UTC)
	dataStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "lan-chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	accounts, err := account.NewService(dataStore, store.DefaultSessionPolicy())
	if err != nil {
		t.Fatalf("account service: %v", err)
	}
	gateway := &fakeGateway{}
	attachmentManager, err := attachment.NewManager(filepath.Join(t.TempDir(), "files"), attachment.Limits{
		MaxUploadBytes: 1024 * 1024, MaxMessageUploadBytes: 3 * 1024 * 1024, UserQuotaBytes: 10 * 1024 * 1024,
		ZipMaxExpandedBytes: 5 * 1024 * 1024, ZipMaxEntries: 100, ZipMaxDepth: 2,
	})
	if err != nil {
		t.Fatalf("attachment manager: %v", err)
	}
	logs := &bytes.Buffer{}
	toolbox := &fakeToolbox{}
	memoryFiles, err := memory.NewFiles(filepath.Join(t.TempDir(), "memory-files"))
	if err != nil {
		t.Fatalf("memory files: %v", err)
	}
	memoryService, err := memory.New(memory.Config{Store: dataStore, Files: memoryFiles, Gateway: gateway, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("memory service: %v", err)
	}
	exchangeRoot := t.TempDir()
	api, err := New(Config{
		Store: dataStore, Accounts: accounts, Gateway: gateway,
		Attachments:  attachmentManager,
		ExchangeRoot: exchangeRoot,
		Tasks:        &fakeTaskRunner{},
		Toolbox:      toolbox,
		Memory:       memoryService,
		Logger:       slog.New(slog.NewTextHandler(logs, nil)), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New API: %v", err)
	}
	httpServer := httptest.NewServer(api.Handler())
	t.Cleanup(func() {
		httpServer.Close()
		_ = dataStore.Close()
	})
	return &testAPI{server: httpServer, handler: api.Handler(), store: dataStore, accounts: accounts, attachments: attachmentManager, exchangeRoot: exchangeRoot, gateway: gateway, toolbox: toolbox, memory: memoryService, logs: logs, now: now}
}

func (api *testAPI) createUser(t *testing.T, username, password string) store.User {
	t.Helper()
	user, err := api.accounts.CreateUser(context.Background(), username, password, api.now)
	if err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return user
}

func (api *testAPI) newBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func (api *testAPI) login(t *testing.T, client *http.Client, username, password string) {
	t.Helper()
	response := api.jsonRequest(t, client, http.MethodPost, "/api/auth/login", map[string]string{"username": username, "password": password}, true, false)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("login status=%d body=%s", response.StatusCode, body)
	}
}

func (api *testAPI) jsonRequest(t *testing.T, client *http.Client, method, path string, body any, origin, csrf bool) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, api.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if origin {
		request.Header.Set("Origin", api.server.URL)
	}
	if csrf {
		request.Header.Set(csrfHeaderName, api.csrfToken(t, client))
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("request %s %s: %v", method, path, err)
	}
	return response
}

func (api *testAPI) csrfToken(t *testing.T, client *http.Client) string {
	t.Helper()
	parsed, err := url.Parse(api.server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	for _, cookie := range client.Jar.Cookies(parsed) {
		if cookie.Name == csrfCookieName {
			return cookie.Value
		}
	}
	t.Fatal("CSRF cookie not found")
	return ""
}

func TestProfileAndMemorySettingsLifecycle(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "settings.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "settings.user", testAlicePassword)

	response := api.jsonRequest(t, client, http.MethodPatch, "/api/settings/profile", map[string]any{"nickname": "设置用户"}, true, true)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("profile update status=%d body=%s", response.StatusCode, body)
	}
	var profile struct {
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Nickname string `json:"nickname"`
		} `json:"user"`
	}
	if err := json.NewDecoder(response.Body).Decode(&profile); err != nil {
		t.Fatal(err)
	}
	if profile.User.Username != "settings.user" || profile.User.Nickname != "设置用户" || profile.User.ID == "" {
		t.Fatalf("unexpected profile: %+v", profile.User)
	}

	response = api.jsonRequest(t, client, http.MethodPut, "/api/settings/memory", map[string]any{
		"content": "# 个人记忆\n\n- 偏好中文。", "expectedVersion": 0,
	}, true, true)
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("memory save status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodPut, "/api/settings/memory", map[string]any{
		"content": "# 个人记忆\n\n- 偏好简洁中文。", "expectedVersion": 1,
	}, true, true)
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("second memory save status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodPut, "/api/settings/memory", map[string]any{
		"content": "# 过期写入", "expectedVersion": 0,
	}, true, true)
	if response.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("stale memory save status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodGet, "/api/settings/memory/revisions", nil, false, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("memory revisions status=%d", response.StatusCode)
	}
	var revisions struct {
		Revisions []struct {
			ID string `json:"id"`
		} `json:"revisions"`
	}
	if err := json.NewDecoder(response.Body).Decode(&revisions); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if len(revisions.Revisions) != 1 {
		t.Fatalf("revision count=%d want 1", len(revisions.Revisions))
	}

	response = api.jsonRequest(t, client, http.MethodPost, "/api/settings/memory/revisions/"+url.PathEscape(revisions.Revisions[0].ID)+"/restore", map[string]any{"expectedVersion": 2}, true, true)
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("memory restore status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodPatch, "/api/settings/memory/auto", map[string]any{"enabled": false}, true, true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("memory auto status=%d", response.StatusCode)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodPost, "/api/settings/memory/generate", map[string]any{}, true, true)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("memory generation request status=%d", response.StatusCode)
	}
	response.Body.Close()
	job, err := api.store.NextMemoryJob(context.Background(), 4, api.now.Add(-5*time.Minute))
	if err != nil || job.Username != "settings.user" {
		t.Fatalf("manual generation with auto disabled did not queue: job=%+v err=%v", job, err)
	}

	response = api.jsonRequest(t, client, http.MethodDelete, "/api/settings/memory", map[string]any{"expectedVersion": 3}, true, true)
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("memory clear status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()
}

func decodeResponse[T any](t *testing.T, response *http.Response) T {
	t.Helper()
	defer response.Body.Close()
	var value T
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return value
}

func TestLoginRequiresOriginAndMutationsRequireCSRF(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "alice", testAlicePassword)
	client := api.newBrowser(t)

	response := api.jsonRequest(t, client, http.MethodPost, "/api/auth/login", map[string]string{"username": "alice", "password": testAlicePassword}, false, false)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("login without Origin status=%d", response.StatusCode)
	}
	response.Body.Close()

	api.login(t, client, "alice", testAlicePassword)
	response = api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "private"}, true, false)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("mutation without CSRF status=%d", response.StatusCode)
	}
	response.Body.Close()

	response = api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "private"}, true, true)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("mutation with CSRF status=%d", response.StatusCode)
	}
	response.Body.Close()
}

func TestLoginCookieSecurityAttributes(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "cookie.user", testAlicePassword)
	client := api.newBrowser(t)
	response := api.jsonRequest(t, client, http.MethodPost, "/api/auth/login", map[string]string{"username": "cookie.user", "password": testAlicePassword}, true, false)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login status=%d", response.StatusCode)
	}
	cookies := response.Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookie count=%d", len(cookies))
	}
	var sessionCookie, csrfCookie *http.Cookie
	for _, cookie := range cookies {
		switch cookie.Name {
		case sessionCookieName:
			sessionCookie = cookie
		case csrfCookieName:
			csrfCookie = cookie
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Path != "/" {
		t.Fatalf("invalid session cookie: %+v", sessionCookie)
	}
	if csrfCookie == nil || csrfCookie.HttpOnly || csrfCookie.SameSite != http.SameSiteStrictMode || csrfCookie.Path != "/" {
		t.Fatalf("invalid CSRF cookie: %+v", csrfCookie)
	}
	if sessionCookie.Secure || csrfCookie.Secure {
		t.Fatal("HTTP downgrade test unexpectedly set Secure cookies")
	}
}

func TestHealthReportsGatewayDegradationWithoutDetails(t *testing.T) {
	api := newTestAPI(t)
	api.gateway.healthErr = errors.New("secret upstream diagnostic")
	response := api.jsonRequest(t, api.newBrowser(t), http.MethodGet, "/api/health", nil, false, false)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read health: %v", err)
	}
	if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), `"openclaw":"unavailable"`) {
		t.Fatalf("unexpected degraded health: status=%d body=%s", response.StatusCode, body)
	}
	if strings.Contains(string(body), "secret upstream diagnostic") {
		t.Fatalf("health leaked internal detail: %s", body)
	}
}

func TestCrossUserConversationAPIAccessIsHidden(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "alice", testAlicePassword)
	api.createUser(t, "bob.user", testBobPassword)
	aliceClient := api.newBrowser(t)
	bobClient := api.newBrowser(t)
	api.login(t, aliceClient, "alice", testAlicePassword)
	api.login(t, bobClient, "bob.user", testBobPassword)

	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, aliceClient, http.MethodPost, "/api/conversations", map[string]string{"title": "Alice only"}, true, true))
	id := created.Conversation.ID

	requests := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/conversations/" + id + "/messages", nil},
		{http.MethodPatch, "/api/conversations/" + id, map[string]string{"title": "Bob edit"}},
		{http.MethodDelete, "/api/conversations/" + id, nil},
	}
	for _, test := range requests {
		response := api.jsonRequest(t, bobClient, test.method, test.path, test.body, test.method != http.MethodGet, test.method != http.MethodGet)
		if response.StatusCode != http.StatusNotFound {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("%s %s status=%d body=%s", test.method, test.path, response.StatusCode, body)
		}
		response.Body.Close()
	}

	response := api.jsonRequest(t, aliceClient, http.MethodGet, "/api/conversations/"+id+"/messages", nil, false, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("owner lost conversation after attacks: %d", response.StatusCode)
	}
	response.Body.Close()
}

func TestSSEReplyPersistsWithoutExposingGatewaySecrets(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "stream.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "stream.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Stream"}, true, true))
	id := created.Conversation.ID

	response := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+id+"/messages", map[string]string{"content": "hello"}, true, true)
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status=%d type=%q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	streamBody, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}
	streamText := string(streamBody)
	for _, wanted := range []string{"event: text.delta", "流式", "回复", "event: response.completed", "event: done"} {
		if !strings.Contains(streamText, wanted) {
			t.Fatalf("stream missing %q: %s", wanted, streamText)
		}
	}
	for _, forbidden := range []string{"resp_test", "lan-chat:", "Bearer ", "test-token"} {
		if strings.Contains(streamText, forbidden) {
			t.Fatalf("stream exposed %q: %s", forbidden, streamText)
		}
	}

	type historyResult struct {
		Messages []store.Message `json:"messages"`
	}
	history := decodeResponse[historyResult](t, api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+id+"/messages", nil, false, false))
	if len(history.Messages) != 2 || history.Messages[1].Content != "流式回复" || history.Messages[1].Status != "completed" {
		t.Fatalf("unexpected persisted history: %+v", history.Messages)
	}
}

func TestChatReplaysDatabaseHistoryWithAnIsolatedSessionPerTurn(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "context.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "context.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Context"}, true, true))

	var requests []openclaw.StreamRequest
	api.gateway.stream = func(_ context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
		requests = append(requests, request)
		answer := "第一答"
		responseID := "resp_context_1"
		if len(requests) == 2 {
			answer = "第二答"
			responseID = "resp_context_2"
		}
		for _, event := range []openclaw.Event{
			{Kind: openclaw.EventCreated, ResponseID: responseID},
			{Kind: openclaw.EventTextDelta, Text: answer},
			{Kind: openclaw.EventCompleted, ResponseID: responseID, Text: answer},
			{Kind: openclaw.EventDone},
		} {
			if err := handle(event); err != nil {
				return err
			}
		}
		return nil
	}
	for _, prompt := range []string{"第一问", "第二问"} {
		response := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/messages", map[string]string{"content": prompt}, true, true)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("send %q status=%d", prompt, response.StatusCode)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
	}
	if len(requests) != 2 {
		t.Fatalf("gateway requests=%d", len(requests))
	}
	if requests[0].SessionKey == requests[1].SessionKey || !strings.Contains(requests[0].SessionKey, ":turn:") || !strings.Contains(requests[1].SessionKey, ":turn:") {
		t.Fatalf("turn sessions were not isolated: %q %q", requests[0].SessionKey, requests[1].SessionKey)
	}
	if len(requests[0].History) != 0 {
		t.Fatalf("first history=%+v", requests[0].History)
	}
	want := []openclaw.HistoryMessage{{Role: "user", Content: "第一问"}, {Role: "assistant", Content: "第一答"}}
	if len(requests[1].History) != len(want) {
		t.Fatalf("second history=%+v", requests[1].History)
	}
	for index := range want {
		if requests[1].History[index] != want[index] {
			t.Fatalf("second history[%d]=%+v want=%+v", index, requests[1].History[index], want[index])
		}
	}
}

func TestCompletedSnapshotRepairsMissingStreamDelta(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "snapshot.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "snapshot.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Snapshot"}, true, true))
	api.gateway.stream = func(_ context.Context, _ openclaw.StreamRequest, handle openclaw.EventHandler) error {
		for _, event := range []openclaw.Event{
			{Kind: openclaw.EventCreated, ResponseID: "resp_snapshot"},
			{Kind: openclaw.EventTextDelta, Text: "残缺"},
			{Kind: openclaw.EventTextDone, Text: "完整回答"},
			{Kind: openclaw.EventCompleted, ResponseID: "resp_snapshot", Text: "完整回答"},
			{Kind: openclaw.EventDone},
		} {
			if err := handle(event); err != nil {
				return err
			}
		}
		return nil
	}
	response := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/messages", map[string]string{"content": "hello"}, true, true)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "完整回答") {
		t.Fatalf("completed snapshot missing from stream: %s", body)
	}
	type historyResult struct {
		Messages []store.Message `json:"messages"`
	}
	history := decodeResponse[historyResult](t, api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/messages", nil, false, false))
	if len(history.Messages) != 2 || history.Messages[1].Content != "完整回答" || history.Messages[1].Status != "completed" {
		t.Fatalf("authoritative snapshot was not persisted: %+v", history.Messages)
	}
}

func TestChatGeneratedOutputsAreImportedAsAssistantAttachments(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "output.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "output.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Outputs"}, true, true))
	api.gateway.stream = func(_ context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
		const marker = "exact output directory: "
		start := strings.Index(request.Instructions, marker)
		if start < 0 {
			return errors.New("chat output instruction missing")
		}
		outputDirectory := request.Instructions[start+len(marker):]
		if end := strings.IndexByte(outputDirectory, '\n'); end >= 0 {
			outputDirectory = outputDirectory[:end]
		}
		turnReference := filepath.Base(filepath.Dir(outputDirectory))
		if !strings.Contains(request.Instructions, "lan-artifact SPEC.json "+turnReference) {
			return errors.New("chat turn reference missing")
		}
		grantPaths, err := filepath.Glob(filepath.Join(filepath.Dir(outputDirectory), ".artifact-grant-*.json"))
		if err != nil || len(grantPaths) != 1 {
			return fmt.Errorf("chat artifact grant lookup failed: count=%d error=%v", len(grantPaths), err)
		}
		grantPath := grantPaths[0]
		grantData, err := os.ReadFile(grantPath)
		if err != nil {
			return err
		}
		var grant artifactGrant
		if err := json.Unmarshal(grantData, &grant); err != nil {
			return err
		}
		if grant.Version != 1 || grant.OutputsDirectory != outputDirectory || grant.ExpiresAtUnix <= api.now.Unix() {
			return fmt.Errorf("invalid artifact grant: %+v", grant)
		}
		if err := os.WriteFile(filepath.Join(outputDirectory, "summary.txt"), []byte("generated summary\n"), 0o660); err != nil {
			return err
		}
		png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
		if err := os.WriteFile(filepath.Join(outputDirectory, "chart.png"), png, 0o660); err != nil {
			return err
		}
		for _, event := range []openclaw.Event{
			{Kind: openclaw.EventCreated, ResponseID: "resp_outputs"},
			{Kind: openclaw.EventTextDelta, Text: "文件已生成"},
			{Kind: openclaw.EventCompleted, ResponseID: "resp_outputs", Text: "文件已生成"},
			{Kind: openclaw.EventDone},
		} {
			if err := handle(event); err != nil {
				return err
			}
		}
		return nil
	}
	response := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/messages", map[string]string{"content": "生成文件"}, true, true)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "summary.txt") || !strings.Contains(string(body), "chart.png") || strings.Contains(string(body), "output.warning") {
		t.Fatalf("generated attachments missing from completed event: %s", body)
	}
	type historyResult struct {
		Messages []store.Message `json:"messages"`
	}
	history := decodeResponse[historyResult](t, api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/messages", nil, false, false))
	if len(history.Messages) != 2 || len(history.Messages[1].Attachments) != 2 {
		t.Fatalf("generated attachments were not persisted: %+v", history.Messages)
	}
	for _, item := range history.Messages[1].Attachments {
		if item.MessageID != history.Messages[1].ID || item.ProcessingMode != "stored_only" {
			t.Fatalf("attachment is not bound to assistant message: %+v", item)
		}
		download := api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/attachments/"+item.ID, nil, false, false)
		if download.StatusCode != http.StatusOK {
			t.Fatalf("download %s status=%d", item.DisplayName, download.StatusCode)
		}
		download.Body.Close()
	}
	type outputsResult struct {
		Outputs []store.Attachment `json:"outputs"`
	}
	listedOutputs := decodeResponse[outputsResult](t, api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/outputs", nil, false, false))
	if len(listedOutputs.Outputs) != 2 {
		t.Fatalf("conversation output folder=%+v", listedOutputs.Outputs)
	}
	selectedIDs := []string{listedOutputs.Outputs[0].ID, listedOutputs.Outputs[1].ID}
	archiveResponse := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/outputs/download", map[string]any{"attachmentIds": selectedIDs}, true, true)
	archiveBody, err := io.ReadAll(archiveResponse.Body)
	archiveResponse.Body.Close()
	if err != nil || archiveResponse.StatusCode != http.StatusOK {
		t.Fatalf("download output archive status=%d err=%v body=%s", archiveResponse.StatusCode, err, archiveBody)
	}
	archiveReader, err := zip.NewReader(bytes.NewReader(archiveBody), int64(len(archiveBody)))
	if err != nil || len(archiveReader.File) != 2 {
		t.Fatalf("output archive files=%v err=%v", archiveReader.File, err)
	}
	api.createUser(t, "output.other", testBobPassword)
	otherClient := api.newBrowser(t)
	api.login(t, otherClient, "output.other", testBobPassword)
	foreign := history.Messages[1].Attachments[0]
	foreignDownload := api.jsonRequest(t, otherClient, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/attachments/"+foreign.ID, nil, false, false)
	if foreignDownload.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user generated output status=%d", foreignDownload.StatusCode)
	}
	foreignDownload.Body.Close()
	foreignList := api.jsonRequest(t, otherClient, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/outputs", nil, false, false)
	if foreignList.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user output folder status=%d", foreignList.StatusCode)
	}
	foreignList.Body.Close()
	foreignArchive := api.jsonRequest(t, otherClient, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/outputs/download", map[string]any{"attachmentIds": []string{foreign.ID}}, true, true)
	if foreignArchive.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user output archive status=%d", foreignArchive.StatusCode)
	}
	foreignArchive.Body.Close()
	entries, err := os.ReadDir(api.exchangeRoot)
	if err != nil || len(entries) != 0 {
		t.Fatalf("chat exchange was not cleaned: entries=%v err=%v", entries, err)
	}
}

func TestLoginFailureIsRateLimited(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "limited.user", testAlicePassword)
	client := api.newBrowser(t)
	for attempt := 1; attempt <= 6; attempt++ {
		response := api.jsonRequest(t, client, http.MethodPost, "/api/auth/login", map[string]string{"username": "limited.user", "password": "wrong password value"}, true, false)
		if attempt <= 5 && response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d want 401", attempt, response.StatusCode)
		}
		if attempt == 6 && response.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt %d status=%d want 429", attempt, response.StatusCode)
		}
		response.Body.Close()
	}
}

func TestGatewayFailureBecomesExplicitStreamError(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "failure.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "failure.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Failure"}, true, true))
	api.gateway.streamErr = &openclaw.HTTPStatusError{StatusCode: 503}
	response := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/messages", map[string]string{"content": "hello"}, true, true)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read failure stream: %v", err)
	}
	if !strings.Contains(string(body), `"code":"gateway_unavailable"`) || !strings.Contains(string(body), "AI 暂时不可用") {
		t.Fatalf("missing explicit Gateway error: %s", body)
	}
	type historyResult struct {
		Messages []store.Message `json:"messages"`
	}
	history := decodeResponse[historyResult](t, api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+created.Conversation.ID+"/messages", nil, false, false))
	if len(history.Messages) != 2 || history.Messages[1].Status != "failed" {
		t.Fatalf("Gateway failure did not persist: %+v", history.Messages)
	}
}

func TestStopGenerationCancelsOnlyOwnedRun(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "stop.user", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "stop.user", testAlicePassword)
	type createResult struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[createResult](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": "Stop"}, true, true))

	started := make(chan struct{})
	api.gateway.stream = func(ctx context.Context, _ openclaw.StreamRequest, handle openclaw.EventHandler) error {
		if err := handle(openclaw.Event{Kind: openclaw.EventCreated, ResponseID: "resp_stop"}); err != nil {
			return err
		}
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	payload, _ := json.Marshal(map[string]string{"content": "long task"})
	request, err := http.NewRequest(http.MethodPost, api.server.URL+"/api/conversations/"+created.Conversation.ID+"/messages", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("new stream request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", api.server.URL)
	request.Header.Set(csrfHeaderName, api.csrfToken(t, client))
	type result struct {
		response *http.Response
		err      error
	}
	resultChannel := make(chan result, 1)
	go func() {
		response, err := client.Do(request)
		resultChannel <- result{response: response, err: err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not start")
	}
	stopResponse := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+created.Conversation.ID+"/stop", nil, true, true)
	if stopResponse.StatusCode != http.StatusOK {
		t.Fatalf("stop status=%d", stopResponse.StatusCode)
	}
	stopResponse.Body.Close()
	streamResult := <-resultChannel
	if streamResult.err != nil {
		t.Fatalf("stream request: %v", streamResult.err)
	}
	body, err := io.ReadAll(streamResult.response.Body)
	streamResult.response.Body.Close()
	if err != nil {
		t.Fatalf("read cancelled stream: %v", err)
	}
	if !strings.Contains(string(body), `"code":"generation_cancelled"`) {
		t.Fatalf("missing cancellation event: %s", body)
	}
}

func TestSSEEncodingNeverCreatesInjectedEventLines(t *testing.T) {
	recorder := httptest.NewRecorder()
	if err := writeSSE(recorder, "text.delta", map[string]string{"delta": "hello\nevent: forged\ndata: secret"}); err != nil {
		t.Fatalf("writeSSE: %v", err)
	}
	scanner := bufio.NewScanner(strings.NewReader(recorder.Body.String()))
	eventLines := 0
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "event:") {
			eventLines++
		}
	}
	if eventLines != 1 {
		t.Fatalf("injected SSE event line: %q", recorder.Body.String())
	}
}
