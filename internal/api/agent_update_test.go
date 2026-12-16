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

	// 2. User-facing release/update endpoints are strictly blocked on AgentHandler & relay host
	for _, path := range []string{
		"/api/v1/agents/releases",
		"/api/v1/agents/releases/linux/amd64/download",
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

	// 3. Authenticated user can list and download hosted releases with valid ML-DSA-87 signature header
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

	reqDL := httptest.NewRequest(http.MethodGet, "/api/v1/agents/releases/linux/amd64/download", nil)
	reqDL.SetPathValue("os", "linux")
	reqDL.SetPathValue("arch", "amd64")
	reqDL = reqDL.WithContext(auth.WithPrincipal(reqDL.Context(), principal))
	recDL := httptest.NewRecorder()
	srv.handleUserDownloadAgentRelease(recDL, reqDL)
	if recDL.Code != http.StatusOK {
		t.Fatalf("handleUserDownloadAgentRelease: got %d body=%s", recDL.Code, recDL.Body.String())
	}
	if recDL.Body.String() != string(binData) {
		t.Fatalf("downloaded binary mismatch")
	}

	// Verify the Post-Quantum ML-DSA-87 signature header matches the served bytes & CA cert
	wantSum := sha256.Sum256(binData)
	wantSHA := hex.EncodeToString(wantSum[:])
	if gotSHA := recDL.Header().Get("X-Agent-SHA256"); gotSHA != wantSHA {
		t.Fatalf("X-Agent-SHA256 mismatch: got %s want %s", gotSHA, wantSHA)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(recDL.Header().Get("X-Agent-Signature-B64"))
	if err != nil {
		t.Fatalf("decode X-Agent-Signature-B64: %v", err)
	}
	if err := vpcrypto.VerifyAgentReleaseSignature(srv.ca.Cert, "linux", "amd64", recDL.Header().Get("X-Agent-Version"), wantSHA, int64(len(binData)), sigBytes); err != nil {
		t.Fatalf("ML-DSA-87 release signature verification failed: %v", err)
	}
}
