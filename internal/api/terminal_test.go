package api

import (
	"net/http/httptest"
	"testing"
)

// @owasp OWASP-A06-02, ASVS-V02-02
func TestParseTerminalSize(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		wantCols uint16
		wantRows uint16
	}{
		{"defaults when omitted", "/api/v1/agents/a1/terminal/ws", 100, 28},
		{"valid mobile dimensions", "/api/v1/agents/a1/terminal/ws?cols=48&rows=18", 48, 18},
		{"rejects out of range low", "/api/v1/agents/a1/terminal/ws?cols=5&rows=2", 100, 28},
		{"rejects out of range high", "/api/v1/agents/a1/terminal/ws?cols=999&rows=500", 100, 28},
		{"rejects invalid strings", "/api/v1/agents/a1/terminal/ws?cols=abc&rows=xyz", 100, 28},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.url, nil)
			cols, rows := parseTerminalSize(req, 100, 28)
			if cols != tc.wantCols || rows != tc.wantRows {
				t.Fatalf("parseTerminalSize(%q) = (%d, %d), want (%d, %d)", tc.url, cols, rows, tc.wantCols, tc.wantRows)
			}
		})
	}
}
