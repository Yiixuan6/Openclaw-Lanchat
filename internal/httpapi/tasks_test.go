package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"lan-chat/internal/store"
)

func TestTaskAPIAcceptsUTF8TextInput(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "task.text", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "task.text", testAlicePassword)
	type taskResponse struct {
		Task store.Task `json:"task"`
	}
	created := decodeResponse[taskResponse](t, api.jsonRequest(t, client, http.MethodPost, "/api/tasks", map[string]string{
		"title": "Text input", "prompt": "Read the text file",
	}, true, true))
	content := []byte("验收编号：LC-TXT\n合计：81\n")
	response := api.taskInputUploadRequest(t, client, created.Task.ID, "acceptance.txt", "text/plain; charset=utf-8", content)
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("upload status=%d body=%s", response.StatusCode, body)
	}
	var uploaded struct {
		Input store.TaskInput `json:"input"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.Input.Extension != ".txt" || uploaded.Input.MediaType != "text/plain; charset=utf-8" || uploaded.Input.SizeBytes != int64(len(content)) {
		t.Fatalf("input=%+v", uploaded.Input)
	}
}

func TestTaskAPIAcceptsImageInputAndReturnsCompatibilityWarning(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "task.image", testAlicePassword)
	api.createUser(t, "task.image.outsider", testBobPassword)
	client := api.newBrowser(t)
	outsider := api.newBrowser(t)
	api.login(t, client, "task.image", testAlicePassword)
	api.login(t, outsider, "task.image.outsider", testBobPassword)
	type taskResponse struct {
		Task store.Task `json:"task"`
	}
	created := decodeResponse[taskResponse](t, api.jsonRequest(t, client, http.MethodPost, "/api/tasks", map[string]string{
		"title": "Image input", "prompt": "Try to read the image",
	}, true, true))
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	response := api.taskInputUploadRequest(t, client, created.Task.ID, "acceptance.png", "application/octet-stream", png)
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("upload status=%d body=%s", response.StatusCode, body)
	}
	var uploaded struct {
		Input store.TaskInput `json:"input"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}
	if uploaded.Input.Extension != ".png" || uploaded.Input.MediaType != "image/png" || !strings.Contains(uploaded.Input.Warning, "当前模型") {
		t.Fatalf("input=%+v", uploaded.Input)
	}

	inputPreviewPath := fmt.Sprintf("/api/tasks/%s/inputs/%s/preview", created.Task.ID, uploaded.Input.ID)
	preview := api.jsonRequest(t, client, http.MethodGet, inputPreviewPath, nil, false, false)
	previewBody, _ := io.ReadAll(preview.Body)
	preview.Body.Close()
	if preview.StatusCode != http.StatusOK || !bytes.Equal(previewBody, png) || preview.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("task input preview status=%d type=%q body=%x", preview.StatusCode, preview.Header.Get("Content-Type"), previewBody)
	}
	blockedInput := api.jsonRequest(t, outsider, http.MethodGet, inputPreviewPath, nil, false, false)
	if blockedInput.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user task input preview status=%d", blockedInput.StatusCode)
	}
	blockedInput.Body.Close()

	start := api.jsonRequest(t, client, http.MethodPost, "/api/tasks/"+created.Task.ID+"/start", nil, true, true)
	if start.StatusCode != http.StatusOK {
		t.Fatalf("start task for output preview status=%d", start.StatusCode)
	}
	start.Body.Close()
	claimed, err := api.store.ClaimNextTask(context.Background(), api.now)
	if err != nil || claimed.ID != created.Task.ID {
		t.Fatalf("claim task: task=%+v err=%v", claimed, err)
	}
	storedInput, err := api.store.TaskInputForUser(context.Background(), claimed.UserID, claimed.ID, uploaded.Input.ID)
	if err != nil {
		t.Fatalf("read stored task input: %v", err)
	}
	output, err := api.store.AddTaskOutput(context.Background(), store.TaskOutput{
		ID: "out_image_preview", UserID: claimed.UserID, TaskID: claimed.ID,
		DisplayName: "generated.png", Extension: ".png", MediaType: "image/png",
		SizeBytes: int64(len(png)), SHA256: uploaded.Input.SHA256,
		RelativePath: storedInput.RelativePath, CreatedAt: api.now,
	})
	if err != nil {
		t.Fatalf("add task output: %v", err)
	}
	outputPreviewPath := fmt.Sprintf("/api/tasks/%s/outputs/%s/preview", claimed.ID, output.ID)
	outputPreview := api.jsonRequest(t, client, http.MethodGet, outputPreviewPath, nil, false, false)
	outputBody, _ := io.ReadAll(outputPreview.Body)
	outputPreview.Body.Close()
	if outputPreview.StatusCode != http.StatusOK || !bytes.Equal(outputBody, png) {
		t.Fatalf("task output preview status=%d body=%x logs=%s", outputPreview.StatusCode, outputBody, api.logs.String())
	}
	blockedOutput := api.jsonRequest(t, outsider, http.MethodGet, outputPreviewPath, nil, false, false)
	if blockedOutput.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user task output preview status=%d", blockedOutput.StatusCode)
	}
	blockedOutput.Body.Close()
}

func TestTaskAPIIsolationLifecycleAndRetry(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "task.api.alice", testAlicePassword)
	api.createUser(t, "task.api.bob", testBobPassword)
	alice := api.newBrowser(t)
	bob := api.newBrowser(t)
	api.login(t, alice, "task.api.alice", testAlicePassword)
	api.login(t, bob, "task.api.bob", testBobPassword)

	type taskResponse struct {
		Task store.Task `json:"task"`
	}
	created := decodeResponse[taskResponse](t, api.jsonRequest(t, alice, http.MethodPost, "/api/tasks", map[string]string{"title": "Private task", "prompt": "Create a report"}, true, true))
	if created.Task.Status != "draft" {
		t.Fatalf("created task=%+v", created.Task)
	}

	for _, test := range []struct{ method, path string }{
		{http.MethodGet, "/api/tasks/" + created.Task.ID},
		{http.MethodPost, "/api/tasks/" + created.Task.ID + "/start"},
		{http.MethodDelete, "/api/tasks/" + created.Task.ID},
	} {
		response := api.jsonRequest(t, bob, test.method, test.path, nil, test.method != http.MethodGet, test.method != http.MethodGet)
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("cross-user %s %s status=%d", test.method, test.path, response.StatusCode)
		}
		response.Body.Close()
	}

	start := api.jsonRequest(t, alice, http.MethodPost, "/api/tasks/"+created.Task.ID+"/start", nil, true, true)
	if start.StatusCode != http.StatusOK {
		t.Fatalf("start status=%d", start.StatusCode)
	}
	start.Body.Close()
	stop := api.jsonRequest(t, alice, http.MethodPost, "/api/tasks/"+created.Task.ID+"/stop", nil, true, true)
	if stop.StatusCode != http.StatusOK {
		t.Fatalf("stop status=%d", stop.StatusCode)
	}
	stop.Body.Close()
	retried := decodeResponse[taskResponse](t, api.jsonRequest(t, alice, http.MethodPost, "/api/tasks/"+created.Task.ID+"/retry", nil, true, true))
	if retried.Task.Status != "draft" || retried.Task.RetryOfTaskID != created.Task.ID {
		t.Fatalf("retry=%+v", retried.Task)
	}
	continued := decodeResponse[taskResponse](t, api.jsonRequest(t, alice, http.MethodPost, "/api/tasks/"+created.Task.ID+"/continue", map[string]string{"prompt": "Correct the previous output"}, true, true))
	if continued.Task.ID != created.Task.ID || continued.Task.Status != "queued" || continued.Task.AttemptCount != 2 {
		t.Fatalf("continued=%+v", continued.Task)
	}

	type listResponse struct {
		Tasks []store.Task `json:"tasks"`
	}
	bobList := decodeResponse[listResponse](t, api.jsonRequest(t, bob, http.MethodGet, "/api/tasks", nil, false, false))
	if len(bobList.Tasks) != 0 {
		t.Fatalf("bob saw tasks: %+v", bobList.Tasks)
	}
}

func (api *testAPI) taskInputUploadRequest(t *testing.T, client *http.Client, taskID, filename, contentType string, content []byte) *http.Response {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, strings.ReplaceAll(filename, `"`, `_`)))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, api.server.URL+"/api/tasks/"+taskID+"/inputs", &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", api.server.URL)
	request.Header.Set(csrfHeaderName, api.csrfToken(t, client))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}
