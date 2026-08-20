package openclaw

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestStreamProjectsOpenResponsesEvents(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		request *http.Request,
	) {
		if request.URL.Path != "/v1/responses" {
			t.Errorf("path = %q", request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := request.Header.Get("x-openclaw-agent-id"); got != AgentTechnology {
			t.Errorf("agent header = %q", got)
		}
		if got := request.Header.Get("x-openclaw-session-key"); got != "agent:lan-technology:lan-chat:user-1:conversation-1" {
			t.Errorf("session header = %q", got)
		}

		var body struct {
			Model  string `json:"model"`
			Input  string `json:"input"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if body.Model != "openclaw/lan-technology" {
			t.Errorf("model = %q", body.Model)
		}
		if body.Input != "hello" {
			t.Errorf("input = %q", body.Input)
		}
		if !body.Stream {
			t.Error("stream = false")
		}

		writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		fmt.Fprint(writer, "event: response.created\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n")
		fmt.Fprint(writer, "event: response.in_progress\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.in_progress\"}\n\n")
		fmt.Fprint(writer, "event: response.output_text.delta\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"LAN-\"}\n\n")
		fmt.Fprint(writer, "event: response.output_text.delta\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\n")
		fmt.Fprint(writer, "event: response.completed\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"LAN-OK\"}]}],\"usage\":{\"input_tokens\":4}}}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL:    server.URL,
		Token:      "test-token",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	var events []Event
	err = client.Stream(
		context.Background(),
		StreamRequest{
			AgentID:    AgentTechnology,
			SessionKey: "lan-chat:user-1:conversation-1",
			Input:      "hello",
		},
		func(event Event) error {
			events = append(events, event)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	gotKinds := make([]EventKind, 0, len(events))
	var text strings.Builder
	for _, event := range events {
		gotKinds = append(gotKinds, event.Kind)
		if event.Kind == EventTextDelta {
			text.WriteString(event.Text)
		}
	}

	wantKinds := []EventKind{
		EventCreated,
		EventTextDelta,
		EventTextDelta,
		EventCompleted,
		EventDone,
	}
	if !reflect.DeepEqual(gotKinds, wantKinds) {
		t.Fatalf("event kinds = %#v, want %#v", gotKinds, wantKinds)
	}
	if text.String() != "LAN-OK" {
		t.Fatalf("assembled text = %q", text.String())
	}
	if got := string(events[3].Usage); got != `{"input_tokens":4}` {
		t.Fatalf("usage = %s", got)
	}
	if events[3].Text != "LAN-OK" {
		t.Fatalf("final text = %q", events[3].Text)
	}
}

func TestGatewaySessionKeyScopesEveryDepartmentAgent(t *testing.T) {
	t.Parallel()

	logical := "lan-chat:user-1:conversation-1"
	for _, agentID := range []string{AgentID, AgentTechnology, AgentBusiness} {
		agentID := agentID
		t.Run(agentID, func(t *testing.T) {
			t.Parallel()
			want := "agent:" + agentID + ":" + logical
			if got := gatewaySessionKey(agentID, logical); got != want {
				t.Fatalf("gatewaySessionKey() = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamCompletedTextIsAuthoritativeAcrossOutputItems(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: response.output_text.delta\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
		fmt.Fprint(writer, "event: response.completed\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_final\",\"output\":[{\"type\":\"reasoning\",\"content\":[{\"type\":\"output_text\",\"text\":\"hidden\"}]},{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"完整\"},{\"type\":\"output_text\",\"text\":\"回答\"}]}]}}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: "test-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	var final string
	err = client.Stream(context.Background(), StreamRequest{SessionKey: "lan-chat:u:c", Input: "hello"}, func(event Event) error {
		if event.Kind == EventCompleted {
			final = event.Text
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if final != "完整回答" {
		t.Fatalf("final=%q", final)
	}
}

func TestStreamRejectsDoneBeforeCompleted(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: response.output_text.delta\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: "test-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	err = client.Stream(context.Background(), StreamRequest{SessionKey: "lan-chat:u:c", Input: "hello"}, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "response.completed") {
		t.Fatalf("error=%v", err)
	}
}

func TestValidateStreamRequestRejectsNonDepartmentAgent(t *testing.T) {
	err := validateStreamRequest(StreamRequest{
		AgentID:    "main",
		SessionKey: "lan-chat:user-1:conversation-1",
		Input:      "hello",
	})
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("error=%v want agent not allowed", err)
	}
}

func TestStreamBuildsStructuredUntrustedFileInput(t *testing.T) {
	t.Parallel()
	fileData := []byte("locally extracted text")
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct {
			Input        json.RawMessage `json:"input"`
			Instructions string          `json:"instructions"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		var items []struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
					Filename  string `json:"filename"`
				} `json:"source"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body.Input, &items); err != nil {
			t.Fatalf("decode structured input: %v", err)
		}
		if body.Instructions != "trusted task boundary" {
			t.Fatalf("instructions=%q", body.Instructions)
		}
		if len(items) != 1 || items[0].Type != "message" || items[0].Role != "user" || len(items[0].Content) != 2 {
			t.Fatalf("unexpected items: %+v", items)
		}
		if items[0].Content[0].Type != "input_text" || items[0].Content[0].Text != "analyze" {
			t.Fatalf("unexpected text part: %+v", items[0].Content[0])
		}
		source := items[0].Content[1].Source
		decoded, err := base64.StdEncoding.DecodeString(source.Data)
		if err != nil || string(decoded) != string(fileData) || source.MediaType != "text/plain" || source.Filename != "report.docx.txt" {
			t.Fatalf("unexpected file source: %+v decoded=%q err=%v", source, decoded, err)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: response.completed\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_file\",\"output\":[]}}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: "test-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	err = client.Stream(context.Background(), StreamRequest{
		SessionKey: "lan-chat:u:c", Input: "analyze", Instructions: "trusted task boundary",
		Files: []InputFile{{Filename: "report.docx.txt", MediaType: "text/plain", Data: fileData}},
	}, func(Event) error { return nil })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
}

func TestStreamIncludesAuthoritativeDatabaseHistory(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct {
			Input []struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"input"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if len(body.Input) != 4 {
			t.Fatalf("input=%+v", body.Input)
		}
		want := []struct{ role, content string }{
			{"user", "第一问"}, {"assistant", "第一答"},
			{"user", "失败但已保存的问题"}, {"user", "请继续"},
		}
		for index, expected := range want {
			if body.Input[index].Type != "message" || body.Input[index].Role != expected.role || body.Input[index].Content != expected.content {
				t.Fatalf("input[%d]=%+v want=%+v", index, body.Input[index], expected)
			}
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: response.completed\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_history\",\"output\":[]}}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	client, err := NewClient(Config{BaseURL: server.URL, Token: "test-token", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	err = client.Stream(context.Background(), StreamRequest{
		SessionKey: "lan-chat:u:c:turn:msg_3", Input: "请继续",
		History: []HistoryMessage{
			{Role: "user", Content: "第一问"},
			{Role: "assistant", Content: "第一答"},
			{Role: "user", Content: "失败但已保存的问题"},
		},
	}, func(Event) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
}

func TestStreamReturnsHTTPStatusError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusForbidden)
		fmt.Fprint(writer, `{"error":{"message":"missing scope"}}`)
	}))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL:    server.URL,
		Token:      "test-token",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	err = client.Stream(
		context.Background(),
		StreamRequest{SessionKey: "lan-chat:u:c", Input: "hello"},
		func(Event) error { return nil },
	)

	var statusError *HTTPStatusError
	if !errors.As(err, &statusError) {
		t.Fatalf("error = %v, want HTTPStatusError", err)
	}
	if statusError.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d", statusError.StatusCode)
	}
}

func TestStreamReturnsResponseFailure(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(
		writer http.ResponseWriter,
		_ *http.Request,
	) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "event: response.failed\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"provider unavailable\"}}}\n\n")
	}))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL:    server.URL,
		Token:      "test-token",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	err = client.Stream(
		context.Background(),
		StreamRequest{SessionKey: "lan-chat:u:c", Input: "hello"},
		func(Event) error { return nil },
	)

	var responseError *ResponseError
	if !errors.As(err, &responseError) {
		t.Fatalf("error = %v, want ResponseError", err)
	}
	if responseError.Message != "provider unavailable" {
		t.Fatalf("message = %q", responseError.Message)
	}
}

func TestNewClientRejectsNonLoopbackGateway(t *testing.T) {
	t.Parallel()

	_, err := NewClient(Config{
		BaseURL: "http://192.0.2.10:18789",
		Token:   "test-token",
	})
	if err == nil {
		t.Fatal("NewClient succeeded for a non-loopback Gateway")
	}
}

func TestStreamValidatesSessionNamespace(t *testing.T) {
	t.Parallel()

	client, err := NewClient(Config{
		BaseURL: DefaultBaseURL,
		Token:   "test-token",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	err = client.Stream(
		context.Background(),
		StreamRequest{SessionKey: "main", Input: "hello"},
		func(Event) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "lan-chat:") {
		t.Fatalf("error = %v", err)
	}
}
