package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/config"
)

func TestSPAHandlerServesPWAAssetsWithProperHeaders(t *testing.T) {
	webDir := t.TempDir()
	iconsDir := filepath.Join(webDir, "icons")
	if err := os.MkdirAll(iconsDir, 0o755); err != nil {
		t.Fatalf("mkdir icons: %v", err)
	}
	files := map[string][]byte{
		"index.html":           []byte("<!doctype html><html><body>Vibe Planet</body></html>"),
		"manifest.webmanifest": []byte(`{"name":"Vibe Planet","display":"standalone"}`),
		"sw.js":                []byte(`self.addEventListener('fetch', () => {});`),
		"offline.html":         []byte("<!doctype html><html><body>Offline</body></html>"),
		"icons/icon-192.png":   {0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		"icons/favicon.svg":    []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(webDir, rel), content, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	srv := &Server{cfg: config.ServerConfig{WebDir: webDir}}
	handler := srv.spaHandler()

	cases := []struct {
		name            string
		path            string
		wantContentType string
		wantCache       string
	}{
		{
			name:            "manifest.webmanifest uses application/manifest+json and no-cache",
			path:            "/manifest.webmanifest",
			wantContentType: "application/manifest+json",
			wantCache:       "no-cache",
		},
		{
			name:            "sw.js uses application/javascript and no-cache",
			path:            "/sw.js",
			wantContentType: "application/javascript",
			wantCache:       "no-cache",
		},
		{
			name:            "offline.html uses text/html and no-cache",
			path:            "/offline.html",
			wantContentType: "text/html",
			wantCache:       "no-cache",
		},
		{
			name:            "icons PNG uses image/png and public cache",
			path:            "/icons/icon-192.png",
			wantContentType: "image/png",
			wantCache:       "public, max-age=86400",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", tc.path, rec.Code)
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.Contains(strings.ToLower(ct), tc.wantContentType) {
				t.Fatalf("GET %s Content-Type = %q, want substring %q", tc.path, ct, tc.wantContentType)
			}
			cc := rec.Header().Get("Cache-Control")
			if cc != tc.wantCache {
				t.Fatalf("GET %s Cache-Control = %q, want %q", tc.path, cc, tc.wantCache)
			}
		})
	}
}
