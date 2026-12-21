package agent

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/netproxy"
)

func startAgentCONNECTProxy(t *testing.T, wantUser, wantPass, targetAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	wantAuth := ""
	if wantUser != "" || wantPass != "" {
		wantAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantAuth != "" && r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp"`)
			http.Error(w, "Proxy Authentication Required", http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		hits.Add(1)
		dest := r.Host
		if targetAddr != "" {
			dest = targetAddr
		}
		backend, err := net.DialTimeout("tcp", dest, 3*time.Second)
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

// @owasp OWASP-A02-07, ASVS-V12-07
func TestAgentEnrollDefaultDirectIgnoresHostProxyAndRelayOnlyUsesProxyForRelayOnly(t *testing.T) {
	// Set a dead corporate proxy in host environment (simulating enterprise devbox where
	// HTTPS_PROXY is set for internet tools like claude/codex/npm).
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	ts, ca, _ := newMockEnrollTLSServer(t, "https://localhost", "https://localhost")
	endpointWithPort := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)

	// 1. Default mode ("direct") MUST connect directly to mTLS/server ignoring dead host HTTPS_PROXY!
	stateDir1 := t.TempDir()
	st1, err := Enroll(context.Background(), EnrollOptions{
		ServerURL:    endpointWithPort,
		MTLSEndpoint: endpointWithPort,
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_direct_tok",
		Name:         "corp-devbox",
		StateDir:     stateDir1,
	})
	if err != nil {
		t.Fatalf("expected default direct Enroll to bypass host HTTPS_PROXY, got error: %v", err)
	}
	if st1.Proxy.ControlPlaneMode != "" && st1.Proxy.ControlPlaneMode != netproxy.AgentProxyModeDirect {
		t.Fatalf("expected default proxy mode direct/empty, got %q", st1.Proxy.ControlPlaneMode)
	}

	// 2. relay-only mode: unreachable direct mTLS fails directly (WITHOUT hitting proxy!),
	// then falls back to Relay (--server) THROUGH the authenticated CONNECT proxy!
	backendAddr := strings.TrimPrefix(ts.URL, "https://")
	proxySrv, proxyHits := startAgentCONNECTProxy(t, "agent-proxy-u", "agent-proxy-secret", backendAddr)

	stateDir2 := t.TempDir()
	st2, err := Enroll(context.Background(), EnrollOptions{
		MTLSEndpoint: "https://127.0.0.1:1",          // unreachable direct mTLS listener
		ServerURL:    "https://relay.vibe.example",   // public relay host routed through proxy
		CASHA256:     ca.FingerprintSHA256(),
		Token:        "vpe_relay_tok",
		Name:         "remote-devbox",
		StateDir:     stateDir2,
		InsecureTLS:  true, // mock server cert SAN is localhost/127.0.0.1, not relay.vibe.example
		Proxy: ProxySettings{
			ControlPlaneMode: netproxy.AgentProxyModeRelayOnly,
			ProxyURL:         proxySrv.URL,
			ProxyUsername:    "agent-proxy-u",
			ProxyPassword:    "agent-proxy-secret",
			ChildHTTPSProxy:  "http://child-proxy.corp.local:8080",
			ChildNoProxy:     ".corp.local,10.0.0.0/8",
		},
	})
	if err != nil {
		t.Fatalf("expected relay-only Enroll through CONNECT proxy to succeed, got: %v", err)
	}
	if proxyHits.Load() < 1 {
		t.Fatalf("expected Relay enrollment to traverse CONNECT proxy, got %d hits", proxyHits.Load())
	}
	if st2.Proxy.ControlPlaneMode != netproxy.AgentProxyModeRelayOnly || st2.Proxy.ProxyURL != proxySrv.URL {
		t.Fatalf("expected persisted relay-only proxy settings, got %+v", st2.Proxy)
	}
	if st2.Proxy.ChildHTTPSProxy != "http://child-proxy.corp.local:8080" {
		t.Fatalf("expected persisted ChildHTTPSProxy, got %q", st2.Proxy.ChildHTTPSProxy)
	}

	loaded, _, _, _, err := LoadCredentials(stateDir2)
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	if loaded.Proxy.ControlPlaneMode != netproxy.AgentProxyModeRelayOnly || loaded.Proxy.ProxyPassword != "agent-proxy-secret" {
		t.Fatalf("persisted proxy settings mismatch: %+v", loaded.Proxy)
	}
}

// @owasp OWASP-A02-07, ASVS-V13-10
func TestSanitizedEnvSeparatesChildProxyAndStripsControlPlaneProxySecrets(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://host-proxy.corp.local:8080")
	t.Setenv("HTTP_PROXY", "http://host-proxy.corp.local:8080")
	t.Setenv("NO_PROXY", ".corp.local")
	t.Setenv("VP_AGENT_PROXY_PASSWORD", "cp-proxy-secret-do-not-leak")
	t.Setenv("VP_AGENT_PROXY_USERNAME", "cp-proxy-user")
	t.Setenv("VP_AGENT_PROXY_URL", "http://cp-proxy.internal:3128")
	t.Setenv("VP_PROXY_PASSWORD", "server-proxy-secret-do-not-leak")

	// 1. Without child proxy override: host HTTP_PROXY/HTTPS_PROXY/NO_PROXY are preserved for AI CLIs/git,
	// while VP_AGENT_PROXY_* and VP_PROXY_* control-plane secrets are stripped!
	SetChildProxyEnv("", "", "")
	t.Cleanup(func() { SetChildProxyEnv("", "", "") })

	env1 := SanitizedEnv("/tmp/work")
	envMap1 := envSliceToMap(env1)
	if envMap1["HTTPS_PROXY"] != "http://host-proxy.corp.local:8080" {
		t.Fatalf("expected host HTTPS_PROXY preserved for child AI CLI, got %q", envMap1["HTTPS_PROXY"])
	}
	for _, kv := range env1 {
		if strings.Contains(kv, "cp-proxy-secret-do-not-leak") || strings.Contains(kv, "server-proxy-secret-do-not-leak") ||
			strings.HasPrefix(strings.ToUpper(kv), "VP_AGENT_PROXY_") || strings.HasPrefix(strings.ToUpper(kv), "VP_PROXY_") {
			t.Fatalf("control-plane proxy secret leaked into SanitizedEnv: %s", kv)
		}
	}

	// 2. With explicit ChildProxyEnv override: child processes receive the separated external proxy env!
	SetChildProxyEnv("http://ai-proxy.corp.local:8080", "http://ai-https-proxy.corp.local:8080", ".corp.local,10.0.0.0/8")
	env2 := SanitizedEnv("/tmp/work")
	envMap2 := envSliceToMap(env2)
	if envMap2["HTTP_PROXY"] != "http://ai-proxy.corp.local:8080" || envMap2["http_proxy"] != "http://ai-proxy.corp.local:8080" {
		t.Fatalf("expected child HTTP_PROXY override, got HTTP_PROXY=%q http_proxy=%q", envMap2["HTTP_PROXY"], envMap2["http_proxy"])
	}
	if envMap2["HTTPS_PROXY"] != "http://ai-https-proxy.corp.local:8080" || envMap2["https_proxy"] != "http://ai-https-proxy.corp.local:8080" {
		t.Fatalf("expected child HTTPS_PROXY override, got HTTPS_PROXY=%q https_proxy=%q", envMap2["HTTPS_PROXY"], envMap2["https_proxy"])
	}
	if envMap2["NO_PROXY"] != ".corp.local,10.0.0.0/8" || envMap2["no_proxy"] != ".corp.local,10.0.0.0/8" {
		t.Fatalf("expected child NO_PROXY override, got NO_PROXY=%q no_proxy=%q", envMap2["NO_PROXY"], envMap2["no_proxy"])
	}
}

func envSliceToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestServiceInstallPersistsProxyEnvInSystemdAndLaunchd(t *testing.T) {
	t.Run("linux systemd persists proxy env vars in 0600 unit file", func(t *testing.T) {
		home := t.TempDir()
		xdg := filepath.Join(home, ".config")
		stateDir := filepath.Join(home, ".vibe-planet-agent")

		mgr := &ServiceManager{
			GOOS:          "linux",
			HomeDir:       home,
			XDGConfigHome: xdg,
			UID:           1000,
			ExecPath:      "/usr/local/bin/vibe-planet-agent",
			EnvPath:       "/usr/local/bin:/usr/bin",
			ProxyEnv: map[string]string{
				"HTTPS_PROXY": "http://proxy.corp.local:8080",
				"HTTP_PROXY":  "http://proxy.corp.local:8080",
				"NO_PROXY":    "localhost,127.0.0.1,.corp.local",
			},
			RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				return []byte("ok"), nil
			},
		}

		res, err := mgr.Install(context.Background(), ServiceOptions{StateDir: stateDir})
		if err != nil {
			t.Fatalf("Install: %v", err)
		}
		raw, err := os.ReadFile(res.ServicePath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		unit := string(raw)
		for _, want := range []string{
			`Environment="HTTP_PROXY=http://proxy.corp.local:8080"`,
			`Environment="HTTPS_PROXY=http://proxy.corp.local:8080"`,
			`Environment="NO_PROXY=localhost,127.0.0.1,.corp.local"`,
		} {
			if !strings.Contains(unit, want) {
				t.Errorf("systemd unit missing %q:\n%s", want, unit)
			}
		}
	})

	t.Run("macos launchd persists proxy env vars in 0600 plist", func(t *testing.T) {
		home := t.TempDir()
		stateDir := filepath.Join(home, ".vibe-planet-agent")

		mgr := &ServiceManager{
			GOOS:     "darwin",
			HomeDir:  home,
			UID:      501,
			ExecPath: "/opt/homebrew/bin/vibe-planet-agent",
			EnvPath:  "/opt/homebrew/bin:/usr/bin",
			ProxyEnv: map[string]string{
				"HTTPS_PROXY": "http://proxy.corp.local:8080",
				"NO_PROXY":    ".corp.local",
			},
			RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				return []byte("ok"), nil
			},
		}

		res, err := mgr.Install(context.Background(), ServiceOptions{StateDir: stateDir})
		if err != nil {
			t.Fatalf("Install: %v", err)
		}
		raw, err := os.ReadFile(res.ServicePath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		plist := string(raw)
		for _, want := range []string{
			"<key>HTTPS_PROXY</key>",
			"<string>http://proxy.corp.local:8080</string>",
			"<key>NO_PROXY</key>",
			"<string>.corp.local</string>",
		} {
			if !strings.Contains(plist, want) {
				t.Errorf("launchd plist missing %q:\n%s", want, plist)
			}
		}
	})
}
