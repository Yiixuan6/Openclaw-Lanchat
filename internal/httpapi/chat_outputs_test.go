package httpapi

import (
	"strings"
	"testing"
)

func TestChatOutputInstructionsRequireSafeTurnReference(t *testing.T) {
	instructions := chatOutputInstructions(
		"/data/openclaw/lan-chat/exchange/chat_msg_test/outputs",
		"chat_msg_test",
	)
	for _, required := range []string{"lan-artifact SPEC.json chat_msg_test", "mandatory", "do not add --grant", "shared agent workspace"} {
		if !strings.Contains(instructions, required) {
			t.Fatalf("chat output instructions missing %q: %s", required, instructions)
		}
	}
}

func TestSanitizeArtifactReferencesHidesPrivateServerPath(t *testing.T) {
	input := "已生成：ARTIFACT /data/openclaw/lan-chat/exchange/chat_msg_test/outputs/chart-abc123.png（PNG）"
	got := sanitizeArtifactReferences(input)
	if strings.Contains(got, "/data/openclaw") || !strings.Contains(got, "ARTIFACT chart-abc123.png") {
		t.Fatalf("private artifact reference was not sanitized: %s", got)
	}
	if !containsArtifactReference(got) {
		t.Fatalf("sanitized artifact marker was not detected: %s", got)
	}
}
