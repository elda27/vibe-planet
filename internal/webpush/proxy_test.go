package webpush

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

func startPushCONNECTProxy(t *testing.T, wantUser, wantPass, targetAddr string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	wantAuth := ""
	if wantUser != "" || wantPass != "" {
		wantAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantAuth != "" && r.Header.Get("Proxy-Authorization") != wantAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="corp-proxy"`)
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
func TestWebPushClientRoutesViaAuthenticatedEnterpriseProxyAndBlocksSSRF(t *testing.T) {
	kp, err := GenerateVAPIDKeys("mailto:test@vibe-planet.example")
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	subPriv, p256dh, authB64, authRaw := generateSubscriberKeys(t)

	var receivedBody []byte
	pushBackend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer pushBackend.Close()
	backendAddr := strings.TrimPrefix(pushBackend.URL, "https://")

	proxySrv, proxyHits := startPushCONNECTProxy(t, "pushsvc", "push-pass-999", backendAddr)

	mgr := netproxy.NewManager(config.OutboundProxyConfig{
		Mode: config.ProxyModeDirect,
		WebPush: config.ServiceProxyOverride{
			Mode:     config.ProxyModeCustom,
			ProxyURL: proxySrv.URL,
			Username: "pushsvc",
			Password: "push-pass-999",
		},
	})

	client := NewClientWithProxyManagerAndTLSForTest(kp, mgr, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // local httptest backend TLS cert
	})

	// 1. Valid public Web Push endpoint succeeds through authenticated corporate proxy
	payload := []byte(`{"title":"Build Ready","body":"Deployment complete"}`)
	err = client.Send(context.Background(), Subscription{
		Endpoint: "https://fcm.googleapis.com/fcm/send/enterprise-token-1",
		P256DH:   p256dh,
		Auth:     authB64,
	}, payload, SendOptions{Urgency: "high"})
	if err != nil {
		t.Fatalf("Web Push via corporate proxy failed: %v", err)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxy CONNECT hit, got %d", proxyHits.Load())
	}
	plain := decryptRFC8291(t, receivedBody, subPriv, authRaw)
	if string(plain) != string(payload) {
		t.Fatalf("decrypted payload mismatch: got %q want %q", string(plain), string(payload))
	}

	// 2. Internal/single-label/K8s/metadata endpoints MUST STILL BE BLOCKED before touching proxy
	for _, blocked := range []string{
		"https://vibe-planet/internal",
		"https://vibe-planet.vibe-planet.svc.cluster.local/push",
		"https://10.0.0.5/push",
		"https://169.254.169.254/latest/meta-data/",
		"https://fcm.googleapis.com:8443/fcm/send/x",
	} {
		if err := client.Send(context.Background(), Subscription{
			Endpoint: blocked,
			P256DH:   p256dh,
			Auth:     authB64,
		}, payload, SendOptions{}); err == nil {
			t.Errorf("expected SSRF endpoint %q to be rejected even with proxy configured", blocked)
		}
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("blocked SSRF endpoints must not hit proxy (hits=%d)", proxyHits.Load())
	}

	// 3. Hot-reload to wrong password fails cleanly without leaking password
	mgr.Update(config.OutboundProxyConfig{
		Mode: config.ProxyModeDirect,
		WebPush: config.ServiceProxyOverride{
			Mode:     config.ProxyModeCustom,
			ProxyURL: proxySrv.URL,
			Username: "pushsvc",
			Password: "wrong-push-password-secret",
		},
	})
	err = client.Send(context.Background(), Subscription{
		Endpoint: "https://fcm.googleapis.com/fcm/send/enterprise-token-2",
		P256DH:   p256dh,
		Auth:     authB64,
	}, payload, SendOptions{})
	if err == nil {
		t.Fatal("expected auth failure with wrong proxy password")
	}
	if strings.Contains(err.Error(), "wrong-push-password-secret") {
		t.Fatalf("WebPush error leaked proxy password: %v", err)
	}
}
