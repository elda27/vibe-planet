package kanban

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	"github.com/elda27/vibe-planet/internal/netproxy"
)

func startGitHubCONNECTProxy(t *testing.T, wantUser, wantPass, targetAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp"`)
			http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		hits.Add(1)
		backend, err := net.DialTimeout("tcp", targetAddr, 3*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			backend.Close()
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		clientConn, bufRW, err := hj.Hijack()
		if err != nil {
			backend.Close()
			return
		}
		_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer backend.Close()
			defer clientConn.Close()
			if bufRW.Reader.Buffered() > 0 {
				_, _ = io.CopyN(backend, bufRW.Reader, int64(bufRW.Reader.Buffered()))
			}
			_, _ = io.Copy(backend, clientConn)
		}()
		go func() {
			defer backend.Close()
			defer clientConn.Close()
			_, _ = io.Copy(clientConn, backend)
		}()
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// @owasp OWASP-A01-21, ASVS-V13-09
func TestSafeGitHubHTTPClientWithAuthenticatedProxyAndSSRFDefense(t *testing.T) {
	ghBackend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"number":7,"title":"Enterprise proxy issue","state":"open","html_url":"https://github.com/octocat/corp/issues/7"}]`))
	}))
	defer ghBackend.Close()
	backendAddr := strings.TrimPrefix(ghBackend.URL, "https://")

	proxySrv, hits := startGitHubCONNECTProxy(t, "ghuser", "ghpass-123", backendAddr)

	mgr := netproxy.NewManager(config.OutboundProxyConfig{
		Mode:       config.ProxyModeCustom,
		HTTPSProxy: proxySrv.URL,
		Username:   "ghuser",
		Password:   "ghpass-123",
	})

	client := NewSafeGitHubHTTPClientWithProxyAndTLSForTest(mgr, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // local httptest cert
	})

	issues, err := FetchGitHubIssues(context.Background(), client, "https://api.github.com", "octocat/corp", "ghp_tok", "open", "")
	if err != nil {
		t.Fatalf("FetchGitHubIssues via corporate proxy failed: %v", err)
	}
	if len(issues) != 1 || issues[0].Number != 7 {
		t.Fatalf("unexpected issues: %+v", issues)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 proxy CONNECT hit, got %d", hits.Load())
	}

	// Internal target must still be blocked BEFORE reaching proxy
	if _, err := FetchGitHubIssues(context.Background(), client, "https://10.0.0.10", "octocat/corp", "ghp_tok", "open", ""); err == nil {
		t.Fatal("expected internal IP GitHub API base URL to be blocked even via proxy")
	}
	if _, err := FetchGitHubIssues(context.Background(), client, "https://vibe-planet", "octocat/corp", "ghp_tok", "open", ""); err == nil {
		t.Fatal("expected single-label internal host to be blocked even via proxy")
	}
	if hits.Load() != 1 {
		t.Fatalf("blocked SSRF targets must not hit proxy (hits=%d)", hits.Load())
	}
}
