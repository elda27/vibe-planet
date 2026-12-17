package kanban

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

	// 3. Direct DialContext against loopback / private / link-local must be rejected
	tr, ok := safeClient.Transport.(*http.Transport)
	if !ok || tr.DialContext == nil {
		t.Fatal("expected safe GitHub HTTP client transport to define custom DialContext")
	}
	for _, addr := range []string{"127.0.0.1:443", "169.254.169.254:80", "10.0.0.1:443", "192.168.1.1:443", "[::1]:443"} {
		conn, err := tr.DialContext(ctx, "tcp", addr)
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
