package kanban

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp ASVS-V02-04
func TestParseGitHubRepoValidation(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"octocat/hello-world", "octocat/hello-world"},
		{"https://github.com/octocat/hello-world", "octocat/hello-world"},
		{"https://github.com/octocat/hello-world.git", "octocat/hello-world"},
		{"https://www.github.com/octocat/repo_name.1/", "octocat/repo_name.1"},
		{"git@github.com:octocat/hello-world.git", "octocat/hello-world"},
	}
	for _, tc := range valid {
		got, err := ParseGitHubRepo(tc.in)
		if err != nil {
			t.Errorf("ParseGitHubRepo(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseGitHubRepo(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"onlyowner",
		"owner/repo/extra",
		"../etc",
		"owner/..",
		"../owner/repo",
		"owner/repo?state=open",
		"owner/repo#frag",
		"owner/repo%2f..%2fadmin",
		"owner name/repo",
		"https://evil.example/owner/repo",
		"http://github.com/owner/repo",
		"https://169.254.169.254/latest/meta-data",
		"https://user:pass@github.com/owner/repo",
		"https://github.com/owner/repo?foo=bar",
		"git@evil.example:owner/repo.git",
	}
	for _, in := range invalid {
		if got, err := ParseGitHubRepo(in); err == nil {
			t.Errorf("ParseGitHubRepo(%q) expected error, got %q", in, got)
		}
	}
}

// @owasp OWASP-A01-16, ASVS-V13-02
func TestFetchGitHubIssuesSafeHTTPClientBlocksInternalSSRF(t *testing.T) {
	// Local loopback server simulating internal network target
	internalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer internalSrv.Close()

	safeClient := NewSafeGitHubHTTPClient()
	if safeClient.Timeout <= 0 {
		t.Fatal("expected safe GitHub HTTP client to enforce a non-zero timeout")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Direct request to loopback/internal IP via default safe client must be blocked by DialContext / URL check
	_, err := FetchGitHubIssues(ctx, nil, internalSrv.URL, "octocat/hello-world", "", "open", "")
	if err == nil {
		t.Fatal("expected FetchGitHubIssues with nil client to block loopback/internal HTTP endpoint")
	}

	// 2. Safe client CheckRedirect must reject redirects to internal/non-HTTPS targets
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	if safeClient.CheckRedirect == nil {
		t.Fatal("expected safe GitHub HTTP client to configure CheckRedirect")
	}
	if err := safeClient.CheckRedirect(req, []*http.Request{req}); err == nil {
		t.Fatal("expected CheckRedirect to reject redirect to metadata IP")
	}
	httpsLoopback, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1/secret", nil)
	if err := safeClient.CheckRedirect(httpsLoopback, []*http.Request{httpsLoopback}); err == nil {
		t.Fatal("expected CheckRedirect to reject redirect to loopback IP")
	}
	httpsPrivate, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://10.0.0.1/internal", nil)
	if err := safeClient.CheckRedirect(httpsPrivate, []*http.Request{httpsPrivate}); err == nil {
		t.Fatal("expected CheckRedirect to reject redirect to RFC1918 private IP")
	}

	// 3. Direct DialDirectContext against loopback / private / link-local must be rejected
	tr, ok := safeClient.Transport.(*netproxy.SafeTransport)
	if !ok {
		t.Fatal("expected safe GitHub HTTP client transport to be *netproxy.SafeTransport")
	}
	for _, addr := range []string{"127.0.0.1:443", "169.254.169.254:80", "10.0.0.1:443", "192.168.1.1:443", "[::1]:443"} {
		conn, err := tr.DialDirectContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			t.Errorf("expected DialContext to block internal address %s", addr)
		} else if !strings.Contains(strings.ToLower(err.Error()), "blocked") && !strings.Contains(strings.ToLower(err.Error()), "internal") && !strings.Contains(strings.ToLower(err.Error()), "non-public") {
			// Still blocked, good, but ensure it's our SSRF policy error, not connection refused
			t.Errorf("expected SSRF policy block error for %s, got: %v", addr, err)
		}
	}
}

// @owasp OWASP-A01-16, ASVS-V13-02
func TestCreateGitHubPullRequest(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":42,"title":"Add worktree support","html_url":"https://github.com/octocat/hello-world/pull/42","draft":true}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	// 1. Default safe client blocks loopback/internal API base URL (SSRF prevention)
	if _, err := CreateGitHubPullRequest(ctx, nil, srv.URL, "octocat/hello-world", "ghp_test", GitHubCreatePRRequest{
		Title: "Add worktree support",
		Head:  "feat/worktree",
		Base:  "main",
	}); err == nil {
		t.Fatal("expected nil client to block loopback endpoint")
	}

	// 2. Explicit test client succeeds and sends proper Authorization + payload
	pr, err := CreateGitHubPullRequest(ctx, srv.Client(), srv.URL, "https://github.com/octocat/hello-world.git", "ghp_secret_123", GitHubCreatePRRequest{
		Title: "Add worktree support",
		Body:  "Detailed PR description",
		Head:  "feat/worktree",
		Base:  "main",
		Draft: true,
	})
	if err != nil {
		t.Fatalf("CreateGitHubPullRequest: %v", err)
	}
	if gotPath != "/repos/octocat/hello-world/pulls" {
		t.Fatalf("unexpected path %q", gotPath)
	}
	if gotAuth != "Bearer ghp_secret_123" {
		t.Fatalf("unexpected auth header %q", gotAuth)
	}
	if pr.Number != 42 || pr.HTMLURL != "https://github.com/octocat/hello-world/pull/42" || !pr.Draft {
		t.Fatalf("unexpected PR response: %+v", pr)
	}
}

func TestMapGitHubIssueStatusOpsLabels(t *testing.T) {
	cases := []struct {
		name   string
		state  string
		labels []string
		want   string
	}{
		{"closed wins", "closed", []string{"review:pre-update"}, "done"},
		{"review:triage -> in_review", "open", []string{"kind:vuln", "review:triage"}, "in_review"},
		{"review:pre-update -> in_review", "open", []string{"kind:vuln", "review:pre-update"}, "in_review"},
		{"review:verify -> in_review", "open", []string{"review:verify"}, "in_review"},
		{"review:rollback -> needs_attention", "open", []string{"kind:vuln", "review:rollback"}, "needs_attention"},
		{"route:rollback -> needs_attention", "open", []string{"route:rollback"}, "needs_attention"},
		{"phase:rollback -> needs_attention", "open", []string{"phase:rollback"}, "needs_attention"},
		{"needs-attention -> needs_attention", "open", []string{"needs-attention"}, "needs_attention"},
		{"phase:investigating -> in_progress", "open", []string{"kind:vuln", "phase:investigating"}, "in_progress"},
		{"phase:applying -> in_progress", "open", []string{"phase:applying"}, "in_progress"},
		{"abnormal overrides review label", "open", []string{"review:verify", "route:rollback"}, "needs_attention"},
		{"default todo", "open", []string{"kind:vuln", "env:prod"}, "todo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MapGitHubIssueStatus(tc.state, tc.labels); got != tc.want {
				t.Fatalf("MapGitHubIssueStatus(%q, %v) = %q, want %q", tc.state, tc.labels, got, tc.want)
			}
		})
	}
}

// @owasp OWASP-A01-16, ASVS-V13-02
func TestSyncGitHubRepoLabelsUpsertAndSSRFProtection(t *testing.T) {
	var created []string
	var patched []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_sync_token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body struct {
			Name        string `json:"name"`
			Color       string `json:"color"`
			Description string `json:"description"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.Method {
		case http.MethodPost:
			if body.Name == "kind:vuln" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"Validation Failed","errors":[{"code":"already_exists"}]}`))
				return
			}
			created = append(created, body.Name+"#"+body.Color)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		case http.MethodPatch:
			patched = append(patched, r.URL.EscapedPath()+"#"+body.Color)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	defs := []store.KanbanLabelDef{
		{Name: "kind:vuln", Color: "rose", Description: "Vulnerability", Enabled: true},
		{Name: "review:pre-update", Color: "amber", Description: "Pre-update review", Enabled: true},
		{Name: "kind:disabled", Color: "slate", Description: "Disabled", Enabled: false},
	}

	// 1. Default safe client blocks loopback/internal API base URL (SSRF prevention)
	if _, err := SyncGitHubRepoLabels(context.Background(), nil, srv.URL, "octocat/infra", "ghp_sync_token", defs); err == nil {
		t.Fatal("expected nil client to block loopback endpoint")
	}

	// 2. Explicit test client creates new labels and PATCH-updates existing labels on 422
	n, err := SyncGitHubRepoLabels(context.Background(), srv.Client(), srv.URL, "octocat/infra", "ghp_sync_token", defs)
	if err != nil {
		t.Fatalf("SyncGitHubRepoLabels: %v", err)
	}
	if n != 2 {
		t.Fatalf("synced count = %d, want 2", n)
	}
	if len(created) != 1 || !strings.HasPrefix(created[0], "review:pre-update#") {
		t.Fatalf("unexpected created labels: %v", created)
	}
	if len(patched) != 1 || patched[0] != "/repos/octocat/infra/labels/kind:vuln#e11d48" {
		t.Fatalf("unexpected patched labels: %v", patched)
	}
}
