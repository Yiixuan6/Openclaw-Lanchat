package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"context"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

func TestAttachmentUploadDownloadRangeAndCrossUserIsolation(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "file.owner", testAlicePassword)
	api.createUser(t, "file.outsider", testBobPassword)
	owner := api.newBrowser(t)
	outsider := api.newBrowser(t)
	api.login(t, owner, "file.owner", testAlicePassword)
	api.login(t, outsider, "file.outsider", testBobPassword)
	conversationID := createConversationForTest(t, api, owner, "Files")

	content := []byte("%PDF-1.7\nprivate attachment bytes")
	response := api.uploadRequest(t, owner, conversationID, "../private?.pdf", "application/pdf", content, true)
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("upload status=%d body=%s", response.StatusCode, body)
	}
	var uploaded struct {
		Attachment store.Attachment `json:"attachment"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	response.Body.Close()
	attachment := uploaded.Attachment
	if attachment.DisplayName != "private_.pdf" || attachment.SHA256 == "" || attachment.SizeBytes != int64(len(content)) {
		t.Fatalf("unexpected upload metadata: %+v", attachment)
	}

	downloadPath := fmt.Sprintf("/api/conversations/%s/attachments/%s", conversationID, attachment.ID)
	request, _ := http.NewRequest(http.MethodGet, api.server.URL+downloadPath, nil)
	request.Header.Set("Range", "bytes=5-11")
	rangeResponse, err := owner.Do(request)
	if err != nil {
		t.Fatalf("range download: %v", err)
	}
	rangeBody, _ := io.ReadAll(rangeResponse.Body)
	rangeResponse.Body.Close()
	if rangeResponse.StatusCode != http.StatusPartialContent || string(rangeBody) != string(content[5:12]) || rangeResponse.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("range status=%d body=%q headers=%v", rangeResponse.StatusCode, rangeBody, rangeResponse.Header)
	}

	for _, test := range []struct {
		method string
		csrf   bool
	}{
		{method: http.MethodGet},
		{method: http.MethodDelete, csrf: true},
	} {
		response := api.jsonRequest(t, outsider, test.method, downloadPath, nil, test.csrf, test.csrf)
		if response.StatusCode != http.StatusNotFound {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("cross-user %s status=%d body=%s", test.method, response.StatusCode, body)
		}
		response.Body.Close()
	}

	ownerDownload := api.jsonRequest(t, owner, http.MethodGet, downloadPath, nil, false, false)
	ownerBody, _ := io.ReadAll(ownerDownload.Body)
	ownerDownload.Body.Close()
	if ownerDownload.StatusCode != http.StatusOK || !bytes.Equal(ownerBody, content) {
		t.Fatal("cross-user attempts changed owner attachment")
	}

	unsupportedPreview := api.jsonRequest(t, owner, http.MethodGet, downloadPath+"/preview", nil, false, false)
	if unsupportedPreview.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("PDF preview status=%d want 415", unsupportedPreview.StatusCode)
	}
	unsupportedPreview.Body.Close()
}

func TestImageAttachmentPreviewIsAuthenticatedAndOwnerScoped(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "image.owner", testAlicePassword)
	api.createUser(t, "image.outsider", testBobPassword)
	owner := api.newBrowser(t)
	outsider := api.newBrowser(t)
	api.login(t, owner, "image.owner", testAlicePassword)
	api.login(t, outsider, "image.outsider", testBobPassword)
	conversationID := createConversationForTest(t, api, owner, "Image preview")
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

	upload := api.uploadRequest(t, owner, conversationID, "preview.png", "image/png", png, true)
	if upload.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(upload.Body)
		upload.Body.Close()
		t.Fatalf("image upload status=%d body=%s", upload.StatusCode, body)
	}
	var uploaded struct {
		Attachment store.Attachment `json:"attachment"`
	}
	if err := json.NewDecoder(upload.Body).Decode(&uploaded); err != nil {
		t.Fatalf("decode image upload: %v", err)
	}
	upload.Body.Close()
	if uploaded.Attachment.MediaType != "image/png" || uploaded.Attachment.ProcessingMode != "stored_only" {
		t.Fatalf("image metadata=%+v", uploaded.Attachment)
	}

	previewPath := fmt.Sprintf("/api/conversations/%s/attachments/%s/preview", conversationID, uploaded.Attachment.ID)
	preview := api.jsonRequest(t, owner, http.MethodGet, previewPath, nil, false, false)
	body, _ := io.ReadAll(preview.Body)
	preview.Body.Close()
	if preview.StatusCode != http.StatusOK || !bytes.Equal(body, png) {
		t.Fatalf("owner preview status=%d body=%x", preview.StatusCode, body)
	}
	for header, expected := range map[string]string{
		"Content-Type":                 "image/png",
		"Cache-Control":                "private, no-store",
		"Cross-Origin-Resource-Policy": "same-origin",
		"X-Frame-Options":              "DENY",
	} {
		if preview.Header.Get(header) != expected {
			t.Fatalf("preview %s=%q want %q", header, preview.Header.Get(header), expected)
		}
	}
	if !strings.HasPrefix(preview.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("preview disposition=%q", preview.Header.Get("Content-Disposition"))
	}

	blocked := api.jsonRequest(t, outsider, http.MethodGet, previewPath, nil, false, false)
	if blocked.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user preview status=%d", blocked.StatusCode)
	}
	blocked.Body.Close()

	unauthenticated := api.jsonRequest(t, api.newBrowser(t), http.MethodGet, previewPath, nil, false, false)
	if unauthenticated.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated preview status=%d", unauthenticated.StatusCode)
	}
	unauthenticated.Body.Close()
}

func TestAttachmentUploadRequiresCSRFAndMatchingDeclaredMIME(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "upload.security", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "upload.security", testAlicePassword)
	conversationID := createConversationForTest(t, api, client, "Security")
	content := []byte("%PDF-1.7\nsecurity")

	response := api.uploadRequest(t, client, conversationID, "test.pdf", "application/pdf", content, false)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("upload without CSRF status=%d", response.StatusCode)
	}
	response.Body.Close()

	response = api.uploadRequest(t, client, conversationID, "test.pdf", "text/plain", content, true)
	if response.StatusCode != http.StatusUnsupportedMediaType {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("mismatched MIME status=%d body=%s", response.StatusCode, body)
	}
	response.Body.Close()

	list := api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+conversationID+"/attachments", nil, false, false)
	var listed struct {
		Attachments []store.Attachment `json:"attachments"`
	}
	if err := json.NewDecoder(list.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	list.Body.Close()
	if len(listed.Attachments) != 0 {
		t.Fatalf("rejected uploads left records: %+v", listed.Attachments)
	}
}

func TestAttachmentDeleteRemovesUnattachedFile(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "delete.file", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "delete.file", testAlicePassword)
	conversationID := createConversationForTest(t, api, client, "Delete")
	response := api.uploadRequest(t, client, conversationID, "delete.pdf", "application/pdf", []byte("%PDF-delete"), true)
	var uploaded struct {
		Attachment store.Attachment `json:"attachment"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	response.Body.Close()
	path := fmt.Sprintf("/api/conversations/%s/attachments/%s", conversationID, uploaded.Attachment.ID)
	deleted := api.jsonRequest(t, client, http.MethodDelete, path, nil, true, true)
	if deleted.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status=%d", deleted.StatusCode)
	}
	deleted.Body.Close()
	missing := api.jsonRequest(t, client, http.MethodGet, path, nil, false, false)
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted download status=%d", missing.StatusCode)
	}
	missing.Body.Close()
}

func TestMessageAtomicallyAttachesDOCXAndForwardsExtractedText(t *testing.T) {
	api := newTestAPI(t)
	api.createUser(t, "message.file", testAlicePassword)
	client := api.newBrowser(t)
	api.login(t, client, "message.file", testAlicePassword)
	conversationID := createConversationForTest(t, api, client, "Attached turn")
	docx := zipBytesForHTTP(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   `<w:document xmlns:w="urn:w"><w:body><w:p><w:r><w:t>预算正文</w:t></w:r></w:p></w:body></w:document>`,
	})
	upload := api.uploadRequest(t, client, conversationID, "budget.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", docx, true)
	var uploaded struct {
		Attachment store.Attachment `json:"attachment"`
	}
	if err := json.NewDecoder(upload.Body).Decode(&uploaded); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	upload.Body.Close()
	var gatewayRequest openclaw.StreamRequest
	api.gateway.stream = func(ctx context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
		gatewayRequest = request
		for _, event := range []openclaw.Event{{Kind: openclaw.EventCreated}, {Kind: openclaw.EventTextDelta, Text: "已读取"}, {Kind: openclaw.EventDone}} {
			if err := handle(event); err != nil {
				return err
			}
		}
		return nil
	}
	send := api.jsonRequest(t, client, http.MethodPost, "/api/conversations/"+conversationID+"/messages", map[string]any{
		"content": "检查附件", "attachmentIds": []string{uploaded.Attachment.ID},
	}, true, true)
	streamBody, _ := io.ReadAll(send.Body)
	send.Body.Close()
	if send.StatusCode != http.StatusOK || !bytes.Contains(streamBody, []byte("已读取")) {
		t.Fatalf("send status=%d body=%s", send.StatusCode, streamBody)
	}
	if len(gatewayRequest.Files) != 1 || gatewayRequest.Files[0].MediaType != "text/plain" || !bytes.Contains(gatewayRequest.Files[0].Data, []byte("预算正文")) {
		t.Fatalf("unexpected Gateway files: %+v", gatewayRequest.Files)
	}

	history := api.jsonRequest(t, client, http.MethodGet, "/api/conversations/"+conversationID+"/messages", nil, false, false)
	var historyBody struct {
		Messages []store.Message `json:"messages"`
	}
	if err := json.NewDecoder(history.Body).Decode(&historyBody); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	history.Body.Close()
	if len(historyBody.Messages) != 2 || len(historyBody.Messages[0].Attachments) != 1 || historyBody.Messages[0].Attachments[0].ID != uploaded.Attachment.ID {
		t.Fatalf("attachment not persisted on message: %+v", historyBody.Messages)
	}
	deletePath := fmt.Sprintf("/api/conversations/%s/attachments/%s", conversationID, uploaded.Attachment.ID)
	deleteResponse := api.jsonRequest(t, client, http.MethodDelete, deletePath, nil, true, true)
	if deleteResponse.StatusCode != http.StatusConflict {
		t.Fatalf("attached file deletion status=%d", deleteResponse.StatusCode)
	}
	deleteResponse.Body.Close()
}

func createConversationForTest(t *testing.T, api *testAPI, client *http.Client, title string) string {
	t.Helper()
	type result struct {
		Conversation store.Conversation `json:"conversation"`
	}
	created := decodeResponse[result](t, api.jsonRequest(t, client, http.MethodPost, "/api/conversations", map[string]string{"title": title}, true, true))
	return created.Conversation.ID
}

func (api *testAPI) uploadRequest(t *testing.T, client *http.Client, conversationID, filename, contentType string, content []byte, csrf bool) *http.Response {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, strings.ReplaceAll(filename, `"`, `_`)))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("create multipart part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write multipart content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, api.server.URL+"/api/conversations/"+conversationID+"/attachments", &body)
	if err != nil {
		t.Fatalf("new upload request: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", api.server.URL)
	if csrf {
		request.Header.Set(csrfHeaderName, api.csrfToken(t, client))
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("upload request: %v", err)
	}
	return response
}

func zipBytesForHTTP(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
