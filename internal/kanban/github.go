package kanban

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
)

// GitHubLabel models a label returned by GitHub REST API.
type GitHubLabel struct {
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// GitHubIssue models an issue returned by GitHub REST API.
type GitHubIssue struct {
	Number         int           `json:"number"`
	Title          string        `json:"title"`
	Body           string        `json:"body"`
	State          string        `json:"state"`
	HTMLURL        string        `json:"html_url"`
	Labels         []GitHubLabel `json:"labels"`
	PullRequest    any           `json:"pull_request,omitempty"`
	ParentIssueURL string        `json:"parent_issue_url,omitempty"`
}

// ParentRef represents a resolved parent GitHub issue.
type ParentRef struct {
	Number int
	Title  string
	URL    string
}

var (
	reExplicitParent = regexp.MustCompile(`(?im)(?:^|\s)(?:parent|tracked\s+by|part\s+of|epic|親\s*issue)\s*[:：]?\s*#(\d+)\b`)
	reTaskListChild  = regexp.MustCompile(`(?m)^\s*[-*]\s*\[[ xX]\]\s*#(\d+)\b`)
	reIssueURLNum    = regexp.MustCompile(`/issues/(\d+)$`)
	reGitHubOwner    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	reGitHubRepo     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

func isBlockedExternalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		// CGNAT 100.64.0.0/10 (includes Alibaba metadata 100.100.100.200)
		if ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127 {
			return true
		}
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	// AWS IPv6 IMDS fd00:ec2::254 (already covered by IsPrivate, kept explicit)
	if ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return true
	}
	return false
}

func validateExternalHTTPSURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid external URL: %w", err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("blocked non-HTTPS external URL scheme %q", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("blocked external URL with embedded credentials")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if netproxy.IsInternalHostname(host) {
		return fmt.Errorf("blocked internal host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedExternalIP(ip) {
		return fmt.Errorf("blocked non-public IP %s", host)
	}
	return nil
}

// NewSafeGitHubHTTPClient returns an HTTP client hardened against SSRF with
// enterprise proxy routing, DialContext IP validation, redirect target checking, and strict timeouts.
func NewSafeGitHubHTTPClient() *http.Client {
	return NewSafeGitHubHTTPClientWithProxy(nil)
}

// NewSafeGitHubHTTPClientWithProxy returns an SSRF-hardened GitHub HTTP client wired to proxyMgr.
func NewSafeGitHubHTTPClientWithProxy(proxyMgr *netproxy.Manager) *http.Client {
	return newSafeGitHubHTTPClient(proxyMgr, nil)
}

// NewSafeGitHubHTTPClientWithProxyAndTLSForTest returns a GitHub HTTP client with custom TLS config
// for testing CONNECT proxy tunneling against local httptest backends.
func NewSafeGitHubHTTPClientWithProxyAndTLSForTest(proxyMgr *netproxy.Manager, tlsCfg *tls.Config) *http.Client {
	return newSafeGitHubHTTPClient(proxyMgr, tlsCfg)
}

func newSafeGitHubHTTPClient(proxyMgr *netproxy.Manager, tlsCfg *tls.Config) *http.Client {
	tr := netproxy.NewSafeTransport(netproxy.SafeTransportOptions{
		Service:             netproxy.ServiceGitHub,
		Manager:             proxyMgr,
		Policy:              netproxy.StrictExternalPolicy(0),
		TLSClientConfig:     tlsCfg,
		TLSHandshakeTimeout: 8 * time.Second,
		DialTimeout:         8 * time.Second,
	})
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			return validateExternalHTTPSURL(req.URL.String())
		},
	}
}

// ParseGitHubRepo normalizes a repo input like "owner/repo" or "https://github.com/owner/repo.git".
func ParseGitHubRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("github_repo is required (e.g. owner/repo)")
	}
	if strings.ContainsAny(s, "\r\n\t ") {
		return "", fmt.Errorf("github_repo contains invalid whitespace")
	}
	if strings.HasPrefix(s, "git@") {
		if !strings.HasPrefix(s, "git@github.com:") {
			return "", fmt.Errorf("github_repo must reference github.com")
		}
		s = strings.TrimPrefix(s, "git@github.com:")
	} else if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("invalid github repo url: %w", err)
		}
		if u.Scheme != "https" {
			return "", fmt.Errorf("github_repo URL must use https")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", fmt.Errorf("github_repo URL must not include credentials, query, or fragment")
		}
		host := strings.ToLower(u.Hostname())
		if host != "github.com" && host != "www.github.com" {
			return "", fmt.Errorf("github_repo URL host must be github.com")
		}
		s = strings.Trim(u.Path, "/")
	}
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("github_repo must be in owner/repo format")
	}
	owner, repo := parts[0], parts[1]
	if !reGitHubOwner.MatchString(owner) || !reGitHubRepo.MatchString(repo) || repo == "." || repo == ".." || strings.Contains(repo, "..") {
		return "", fmt.Errorf("github_repo contains invalid owner or repository name")
	}
	return owner + "/" + repo, nil
}

// FetchGitHubIssues retrieves issues (excluding pull requests) from GitHub REST API.
func FetchGitHubIssues(ctx context.Context, client *http.Client, apiBaseURL, repo, token, state, labels string) ([]GitHubIssue, error) {
	normRepo, err := ParseGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiBaseURL) == "" {
		apiBaseURL = "https://api.github.com"
	}
	if client == nil {
		if err := validateExternalHTTPSURL(apiBaseURL); err != nil {
			return nil, err
		}
		client = NewSafeGitHubHTTPClient()
	}
	if state == "" {
		state = "all"
	}
	q := url.Values{}
	q.Set("state", state)
	q.Set("per_page", "100")
	if strings.TrimSpace(labels) != "" {
		q.Set("labels", strings.TrimSpace(labels))
	}
	endpoint := fmt.Sprintf("%s/repos/%s/issues?%s", strings.TrimRight(apiBaseURL, "/"), normRepo, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "vibe-planet-kanban")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch github issues: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read github response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var raw []GitHubIssue
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode github issues: %w", err)
	}

	out := make([]GitHubIssue, 0, len(raw))
	for _, iss := range raw {
		if iss.PullRequest != nil {
			continue
		}
		out = append(out, iss)
	}
	return out, nil
}

// GitHubCreatePRRequest holds parameters for creating a GitHub Pull Request.
type GitHubCreatePRRequest struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Draft bool   `json:"draft,omitempty"`
}

// GitHubPullRequest models the pull request returned by GitHub REST API.
type GitHubPullRequest struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state,omitempty"`
	Draft   bool   `json:"draft,omitempty"`
}

// CreateGitHubPullRequest creates a pull request via GitHub REST API with SSRF protection.
func CreateGitHubPullRequest(ctx context.Context, client *http.Client, apiBaseURL, repo, token string, reqBody GitHubCreatePRRequest) (GitHubPullRequest, error) {
	normRepo, err := ParseGitHubRepo(repo)
	if err != nil {
		return GitHubPullRequest{}, err
	}
	if strings.TrimSpace(token) == "" {
		return GitHubPullRequest{}, fmt.Errorf("github_token is required to create pull request via GitHub API")
	}
	if strings.TrimSpace(reqBody.Title) == "" {
		return GitHubPullRequest{}, fmt.Errorf("PR title is required")
	}
	if strings.TrimSpace(reqBody.Head) == "" || strings.TrimSpace(reqBody.Base) == "" {
		return GitHubPullRequest{}, fmt.Errorf("PR head and base branches are required")
	}
	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	if client == nil {
		if err := validateExternalHTTPSURL(base); err != nil {
			return GitHubPullRequest{}, err
		}
		client = NewSafeGitHubHTTPClient()
	}

	rawJSON, err := json.Marshal(reqBody)
	if err != nil {
		return GitHubPullRequest{}, err
	}
	endpoint := fmt.Sprintf("%s/repos/%s/pulls", base, normRepo)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawJSON))
	if err != nil {
		return GitHubPullRequest{}, err
	}
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "vibe-planet")
	httpReq.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))

	resp, err := client.Do(httpReq)
	if err != nil {
		return GitHubPullRequest{}, fmt.Errorf("github api request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return GitHubPullRequest{}, fmt.Errorf("read github response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return GitHubPullRequest{}, fmt.Errorf("github api returned HTTP %d: %s", resp.StatusCode, msg)
	}
	var pr GitHubPullRequest
	if err := json.Unmarshal(body, &pr); err != nil {
		return GitHubPullRequest{}, fmt.Errorf("decode github pull request: %w", err)
	}
	return pr, nil
}

// ResolveGitHubIssueParents infers parent-child issue relationships from:
// 1. GitHub Sub-issues API `parent_issue_url`
// 2. Explicit child body references (`Parent: #42`, `Tracked by #42`, `Part of #42`, `親Issue: #42`)
// 3. Parent body task lists (`- [ ] #101`, `- [x] #102`)
func ResolveGitHubIssueParents(issues []GitHubIssue) map[int]ParentRef {
	byNum := make(map[int]GitHubIssue, len(issues))
	for _, iss := range issues {
		byNum[iss.Number] = iss
	}
	parents := make(map[int]ParentRef)

	buildRef := func(parentNum int) ParentRef {
		ref := ParentRef{Number: parentNum}
		if p, ok := byNum[parentNum]; ok {
			ref.Title = p.Title
			ref.URL = p.HTMLURL
		}
		return ref
	}

	// Pass 1: GitHub API parent_issue_url and explicit child body markers
	for _, iss := range issues {
		if iss.ParentIssueURL != "" {
			if m := reIssueURLNum.FindStringSubmatch(iss.ParentIssueURL); len(m) >= 2 {
				if pnum, err := strconv.Atoi(m[1]); err == nil && pnum > 0 && pnum != iss.Number {
					parents[iss.Number] = buildRef(pnum)
					continue
				}
			}
		}
		if m := reExplicitParent.FindStringSubmatch(iss.Body); len(m) >= 2 {
			if pnum, err := strconv.Atoi(m[1]); err == nil && pnum > 0 && pnum != iss.Number {
				parents[iss.Number] = buildRef(pnum)
			}
		}
	}

	// Pass 2: Parent body tasklists (`- [ ] #101`)
	for _, iss := range issues {
		for _, m := range reTaskListChild.FindAllStringSubmatch(iss.Body, -1) {
			if len(m) >= 2 {
				if childNum, err := strconv.Atoi(m[1]); err == nil && childNum > 0 && childNum != iss.Number {
					if _, exists := parents[childNum]; !exists {
						parents[childNum] = buildRef(iss.Number)
					}
				}
			}
		}
	}

	return parents
}

// MapGitHubIssuePriority infers Kanban priority from GitHub labels.
func MapGitHubIssuePriority(labels []string) string {
	for _, raw := range labels {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case l == "p0" || l == "urgent" || l == "critical" || strings.Contains(l, "priority:urgent") || strings.Contains(l, "priority:critical"):
			return "urgent"
		case l == "p1" || l == "high" || strings.Contains(l, "priority:high"):
			return "high"
		case l == "p3" || l == "low" || strings.Contains(l, "priority:low"):
			return "low"
		}
	}
	return "medium"
}

// MapGitHubIssueStatus infers initial Kanban status from GitHub state & labels.
// Priority of workflow labels: abnormal/rollback > human review > active phase > backlog > todo.
func MapGitHubIssueStatus(state string, labels []string) string {
	if strings.EqualFold(strings.TrimSpace(state), "closed") {
		return "done"
	}
	hasReview := false
	hasProgress := false
	hasBacklog := false
	for _, raw := range labels {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case l == "needs-attention" || l == "status:needs_attention" || l == "review:rollback" || l == "route:rollback" || l == "phase:rollback":
			return "needs_attention"
		case strings.HasPrefix(l, "review:") || l == "in-review" || l == "review" || l == "status:in_review":
			hasReview = true
		case strings.HasPrefix(l, "phase:") || l == "in-progress" || l == "in progress" || l == "wip" || l == "status:in_progress":
			hasProgress = true
		case l == "backlog" || l == "icebox" || l == "status:backlog":
			hasBacklog = true
		}
	}
	if hasReview {
		return "in_review"
	}
	if hasProgress {
		return "in_progress"
	}
	if hasBacklog {
		return "backlog"
	}
	return "todo"
}

// HasExplicitWorkflowLabel reports whether any label explicitly controls Kanban workflow status.
func HasExplicitWorkflowLabel(labels []string) bool {
	for _, raw := range labels {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case l == "needs-attention" || l == "status:needs_attention" || l == "review:rollback" || l == "route:rollback" || l == "phase:rollback":
			return true
		case strings.HasPrefix(l, "review:") || l == "in-review" || l == "review" || l == "status:in_review":
			return true
		case strings.HasPrefix(l, "phase:") || l == "in-progress" || l == "in progress" || l == "wip" || l == "status:in_progress":
			return true
		case l == "backlog" || l == "icebox" || l == "status:backlog":
			return true
		}
	}
	return false
}

var githubLabelHexColors = map[string]string{
	"slate":   "64748b",
	"sky":     "0284c7",
	"indigo":  "4f46e5",
	"rose":    "e11d48",
	"amber":   "d97706",
	"emerald": "059669",
	"violet":  "7c3aed",
	"cyan":    "0891b2",
	"teal":    "0d9488",
	"orange":  "ea580c",
}

var reHexColor6 = regexp.MustCompile(`^[0-9a-fA-F]{6}$`)

func normalizeGitHubLabelColor(raw string) string {
	c := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "#")
	if hexColor, ok := githubLabelHexColors[c]; ok {
		return hexColor
	}
	if reHexColor6.MatchString(c) {
		return c
	}
	return "64748b"
}

// SyncGitHubRepoLabels upserts enabled KanbanLabelDef entries onto a GitHub repository with SSRF protection.
func SyncGitHubRepoLabels(ctx context.Context, client *http.Client, apiBaseURL, repo, token string, labels []store.KanbanLabelDef) (int, error) {
	normRepo, err := ParseGitHubRepo(repo)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(token) == "" {
		return 0, fmt.Errorf("github_token is required to sync GitHub labels")
	}
	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	if client == nil {
		if err := validateExternalHTTPSURL(base); err != nil {
			return 0, err
		}
		client = NewSafeGitHubHTTPClient()
	}

	synced := 0
	for _, def := range labels {
		if !def.Enabled {
			continue
		}
		name := strings.TrimSpace(def.Name)
		if name == "" || len(name) > 50 {
			continue
		}
		desc := strings.TrimSpace(def.Description)
		if len(desc) > 100 {
			desc = desc[:100]
		}
		payload := map[string]string{
			"name":        name,
			"color":       normalizeGitHubLabelColor(def.Color),
			"description": desc,
		}
		rawBody, err := json.Marshal(payload)
		if err != nil {
			return synced, err
		}

		postURL := fmt.Sprintf("%s/repos/%s/labels", base, normRepo)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(rawBody))
		if err != nil {
			return synced, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "vibe-planet-kanban")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))

		resp, err := client.Do(req)
		if err != nil {
			return synced, fmt.Errorf("create github label %q: %w", name, err)
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			synced++
			continue
		}
		if resp.StatusCode == http.StatusUnprocessableEntity {
			patchURL := fmt.Sprintf("%s/repos/%s/labels/%s", base, normRepo, url.PathEscape(name))
			preq, perr := http.NewRequestWithContext(ctx, http.MethodPatch, patchURL, bytes.NewReader(rawBody))
			if perr != nil {
				return synced, perr
			}
			preq.Header.Set("Accept", "application/vnd.github+json")
			preq.Header.Set("Content-Type", "application/json")
			preq.Header.Set("User-Agent", "vibe-planet-kanban")
			preq.Header.Set("X-GitHub-Api-Version", "2022-11-28")
			preq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))

			presp, perr := client.Do(preq)
			if perr != nil {
				return synced, fmt.Errorf("update github label %q: %w", name, perr)
			}
			pBody, _ := io.ReadAll(io.LimitReader(presp.Body, 512*1024))
			presp.Body.Close()
			if presp.StatusCode < 200 || presp.StatusCode >= 300 {
				return synced, fmt.Errorf("github API returned HTTP %d updating label %q: %s", presp.StatusCode, name, strings.TrimSpace(string(pBody)))
			}
			synced++
			continue
		}
		return synced, fmt.Errorf("github API returned HTTP %d creating label %q: %s", resp.StatusCode, name, strings.TrimSpace(string(respBody)))
	}
	return synced, nil
}
