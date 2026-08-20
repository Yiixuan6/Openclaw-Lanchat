package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToolboxContentSecurityPolicyIsRouteScoped(t *testing.T) {
	handler := securityHeaders(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))

	agent := httptest.NewRecorder()
	handler.ServeHTTP(agent, httptest.NewRequest(http.MethodGet, "/", nil))
	agentPolicy := agent.Header().Get("Content-Security-Policy")
	if strings.Contains(agentPolicy, "unsafe-inline") || strings.Contains(agentPolicy, "worker-src") {
		t.Fatalf("agent CSP was weakened: %s", agentPolicy)
	}

	toolbox := httptest.NewRecorder()
	handler.ServeHTTP(toolbox, httptest.NewRequest(http.MethodGet, "/tools/pdf/", nil))
	toolboxPolicy := toolbox.Header().Get("Content-Security-Policy")
	for _, required := range []string{"worker-src 'self' blob:", "style-src 'self' 'unsafe-inline'"} {
		if !strings.Contains(toolboxPolicy, required) {
			t.Errorf("toolbox CSP missing %q: %s", required, toolboxPolicy)
		}
	}
	if strings.Contains(toolboxPolicy, "unsafe-eval") {
		t.Fatalf("toolbox CSP allows dynamic code execution: %s", toolboxPolicy)
	}
}
