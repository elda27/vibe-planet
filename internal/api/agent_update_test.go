package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elda27/vibe-planet/internal/agentdist"
	"github.com/elda27/vibe-planet/internal/auth"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-08, OWASP-A08-01, ASVS-V05-08, ASVS-V08-09, ASVS-V15-02
func TestAgentReleaseEndpointsSecurityAndSigning(t *testing.T) {
	srv := newTestServer(t)

	relDir := t.TempDir()
	binData := []byte("fake-signed-agent-binary-content")
	if err := os.WriteFile(filepath.Join(relDir, "vibe-planet-agent-linux-amd64"), binData, 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	srv.SetReleaseCatalog(agentdist.NewCatalogForDir(relDir, "1.2.0-pq"))

	// 1. Agent-facing release endpoints require mTLS or PoP auth on BOTH Handler and AgentHandler
	for _, h := range []http.Handler{srv.Handler(), srv.AgentHandler()} {
		for _, path := range []string{
			"/api/v1/agent/releases/latest?os=linux&arch=amd64",
			"/api/v1/agent/releases/download?os=linux&arch=amd64",
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = "vibe-planet-agent.example.com"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 without auth for %s, got %d", path, rec.Code)
			}
		}
	}

	// 2. User-facing release listing/update endpoints remain strictly blocked on AgentHandler & relay host
	for _, path := range []string{
		"/api/v1/agents/releases",
		"/api/v1/agents/agent-1/update",
		"/api/v1/agents/update-all",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.AgentHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("AgentHandler must block %s with 403, got %d", path, rec.Code)
		}

		req2 := httptest.NewRequest(http.MethodGet, path, nil)
		req2.Host = "vibe-planet-agent.example.com"
		rec2 := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden {
			t.Fatalf("Relay host must block %s with 403, got %d", path, rec2.Code)
		}
	}

	// 3. Authenticated user can list hosted releases
	principal := auth.Principal{
		User:       store.User{ID: "u1", Username: "alice", Role: "member"},
		AuthMethod: "session",
	}
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases", nil)
	reqList = reqList.WithContext(auth.WithPrincipal(reqList.Context(), principal))
	recList := httptest.NewRecorder()
	srv.handleListAgentReleases(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("handleListAgentReleases: got %d", recList.Code)
	}
	var listResp struct {
		Releases []agentdist.Release `json:"releases"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode releases: %v", err)
	}
	if len(listResp.Releases) != 1 || listResp.Releases[0].OS != "linux" || listResp.Releases[0].Arch != "amd64" {
		t.Fatalf("unexpected releases list: %+v", listResp.Releases)
	}

	// 4. Public agent binary download works without user auth across base, relay, and mTLS hosts
	//    with valid ML-DSA-87 signature header and ETag conditional response support.
	wantSum := sha256.Sum256(binData)
	wantSHA := hex.EncodeToString(wantSum[:])
	for _, tc := range []struct {
		name    string
		handler http.Handler
		host    string
		ip      string
	}{
		{"base_host", srv.Handler(), "vibe-planet.example.com", "198.51.100.10:1234"},
		{"relay_host", srv.Handler(), "vibe-planet-agent.example.com", "198.51.100.11:1234"},
		{"mtls_handler", srv.AgentHandler(), "agent.vibe-planet.example.com", "198.51.100.12:1234"},
	} {
		reqDL := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
		reqDL.Host = tc.host
		reqDL.RemoteAddr = tc.ip
		recDL := httptest.NewRecorder()
		tc.handler.ServeHTTP(recDL, reqDL)
		if recDL.Code != http.StatusOK {
			t.Fatalf("%s public download: got %d body=%s", tc.name, recDL.Code, recDL.Body.String())
		}
		if recDL.Body.String() != string(binData) {
			t.Fatalf("%s downloaded binary mismatch", tc.name)
		}
		if gotSHA := recDL.Header().Get("X-Agent-SHA256"); gotSHA != wantSHA {
			t.Fatalf("%s X-Agent-SHA256 mismatch: got %s want %s", tc.name, gotSHA, wantSHA)
		}
		etag := recDL.Header().Get("ETag")
		if etag != `"`+wantSHA+`"` {
			t.Fatalf("%s unexpected ETag: got %q", tc.name, etag)
		}
		sigBytes, err := base64.StdEncoding.DecodeString(recDL.Header().Get("X-Agent-Signature-B64"))
		if err != nil {
			t.Fatalf("%s decode X-Agent-Signature-B64: %v", tc.name, err)
		}
		if err := vpcrypto.VerifyAgentReleaseSignature(srv.ca.Cert, "linux", "amd64", recDL.Header().Get("X-Agent-Version"), wantSHA, int64(len(binData)), sigBytes); err != nil {
			t.Fatalf("%s ML-DSA-87 release signature verification failed: %v", tc.name, err)
		}

		// Conditional GET with matching ETag returns 304 Not Modified without body
		req304 := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
		req304.Host = tc.host
		req304.RemoteAddr = tc.ip
		req304.Header.Set("If-None-Match", etag)
		rec304 := httptest.NewRecorder()
		tc.handler.ServeHTTP(rec304, req304)
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("%s conditional download: expected 304, got %d", tc.name, rec304.Code)
		}
	}

	// 5. Invalid OS/Arch tokens and traversal attempts are strictly rejected on both base and relay hosts
	for _, badPath := range []string{
		"/api/v1/agents/releases/../amd64/download",
		"/api/v1/agents/releases/linux/amd64/download/extra",
		"/api/v1/agents/releases/linux%2f../amd64/download",
	} {
		reqBad := httptest.NewRequest(http.MethodGet, badPath, nil)
		reqBad.Host = "vibe-planet-agent.example.com"
		reqBad.RemoteAddr = "198.51.100.20:1234"
		recBad := httptest.NewRecorder()
		srv.Handler().ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusForbidden {
			t.Fatalf("relay host must reject invalid release download path %s with 403, got %d", badPath, recBad.Code)
		}
	}

	reqBadToken := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux-bad/amd64/download", nil)
	reqBadToken.Host = "vibe-planet.example.com"
	reqBadToken.RemoteAddr = "198.51.100.21:1234"
	recBadToken := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBadToken, reqBadToken)
	if recBadToken.Code != http.StatusBadRequest {
		t.Fatalf("invalid os token on base host: expected 400, got %d", recBadToken.Code)
	}

	// 6. Per-IP rate limit protects public downloads from abuse
	for i := 0; i < publicAgentDownloadRateLimit; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
		req.Host = "vibe-planet-agent.example.com"
		req.RemoteAddr = "198.51.100.30:1234"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d within rate limit: expected 200, got %d", i+1, rec.Code)
		}
	}
	reqLimited := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
	reqLimited.Host = "vibe-planet-agent.example.com"
	reqLimited.RemoteAddr = "198.51.100.30:1234"
	recLimited := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recLimited, reqLimited)
	if recLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after exceeding public download rate limit, got %d", recLimited.Code)
	}

	// 7. Concurrency semaphore rejects overflow with 503 Service Unavailable
	for i := 0; i < cap(srv.publicDownloadSem); i++ {
		srv.publicDownloadSem <- struct{}{}
	}
	reqBusy := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
	reqBusy.Host = "vibe-planet-agent.example.com"
	reqBusy.RemoteAddr = "198.51.100.40:1234"
	recBusy := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBusy, reqBusy)
	for i := 0; i < cap(srv.publicDownloadSem); i++ {
		<-srv.publicDownloadSem
	}
	if recBusy.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when public download concurrency limit is reached, got %d", recBusy.Code)
	}
}
