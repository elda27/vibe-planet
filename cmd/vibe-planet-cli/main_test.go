package main

import (
	"net/http"
	"strings"
	"testing"
)

// @owasp ASVS-V01-05
func TestCLIPathAndQueryEscapingPreventsInjection(t *testing.T) {
	t.Run("project_id query parameter is URL escaped", func(t *testing.T) {
		got := buildTasksListPath("proj-1&status=done#frag")
		if got != "/api/v1/tasks?project_id=proj-1%26status%3Ddone%23frag" {
			t.Fatalf("unexpected escaped path: got %q", got)
		}
		if gotEmpty := buildTasksListPath(""); gotEmpty != "/api/v1/tasks" {
			t.Fatalf("expected bare path for empty project_id, got %q", gotEmpty)
		}
	})

	t.Run("task_id path construction rejects traversal and injection payloads", func(t *testing.T) {
		valid, err := buildTaskMovePath("task_123-abc")
		if err != nil {
			t.Fatalf("expected valid task_id to succeed, got %v", err)
		}
		if valid != "/api/v1/tasks/task_123-abc/move" {
			t.Fatalf("unexpected move path: got %q", valid)
		}

		badIDs := []string{
			"",
			"   ",
			"../projects/123",
			"task/../../admin",
			"task?status=done",
			"task#fragment",
			"task%2f..%2fadmin",
			"task with space",
			"task\r\nX-Injected: 1",
			".",
			"..",
		}
		for _, id := range badIDs {
			if p, err := buildTaskMovePath(id); err == nil {
				t.Errorf("expected invalid task_id %q to be rejected, got path %q", id, p)
			} else if strings.Contains(p, "..") {
				t.Errorf("returned path contains traversal: %q", p)
			}
		}
	})
}

func TestCLIHTTPClientProxyPolicyDefaultsToDirectAndHonorsExplicitConfig(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://corp-env-proxy.local:8080")
	req, _ := http.NewRequest(http.MethodGet, "https://vibe-planet.corp.example/api/v1/tasks", nil)

	// 1. Default: direct (non-proxy) even when host HTTPS_PROXY is set
	hc1, err := buildCLIHTTPClient()
	if err != nil {
		t.Fatalf("buildCLIHTTPClient default: %v", err)
	}
	tr1 := hc1.Transport.(*http.Transport)
	if p, err := tr1.Proxy(req); err != nil || p != nil {
		t.Fatalf("expected CLI default direct (nil proxy), got %v (err=%v)", p, err)
	}

	// 2. VP_CLI_PROXY_MODE=env honors HTTPS_PROXY
	t.Setenv("VP_CLI_PROXY_MODE", "env")
	hc2, err := buildCLIHTTPClient()
	if err != nil {
		t.Fatalf("buildCLIHTTPClient env: %v", err)
	}
	tr2 := hc2.Transport.(*http.Transport)
	if p, err := tr2.Proxy(req); err != nil || p == nil || p.Host != "corp-env-proxy.local:8080" {
		t.Fatalf("expected CLI env proxy, got %v (err=%v)", p, err)
	}

	// 3. Explicit VP_CLI_PROXY_URL + Basic auth
	t.Setenv("VP_CLI_PROXY_MODE", "custom")
	t.Setenv("VP_CLI_PROXY_URL", "http://cli-proxy.corp.local:3128")
	t.Setenv("VP_CLI_PROXY_USERNAME", "cliuser")
	t.Setenv("VP_CLI_PROXY_PASSWORD", "clipass")
	hc3, err := buildCLIHTTPClient()
	if err != nil {
		t.Fatalf("buildCLIHTTPClient custom: %v", err)
	}
	tr3 := hc3.Transport.(*http.Transport)
	p3, err := tr3.Proxy(req)
	if err != nil || p3 == nil || p3.Host != "cli-proxy.corp.local:3128" || p3.User == nil || p3.User.Username() != "cliuser" {
		t.Fatalf("unexpected CLI custom proxy: %v (err=%v)", p3, err)
	}
}
