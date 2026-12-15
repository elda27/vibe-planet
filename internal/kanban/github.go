package kanban

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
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
)

// ParseGitHubRepo normalizes a repo input like "owner/repo" or "https://github.com/owner/repo.git".
func ParseGitHubRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "", fmt.Errorf("github_repo is required (e.g. owner/repo)")
	}
	if strings.HasPrefix(s, "git@github.com:") {
		s = strings.TrimPrefix(s, "git@github.com:")
	} else if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("invalid github repo url: %w", err)
		}
		s = strings.Trim(u.Path, "/")
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", fmt.Errorf("github_repo must be in owner/repo format")
	}
	return parts[0] + "/" + parts[1], nil
}

// FetchGitHubIssues retrieves issues (excluding pull requests) from GitHub REST API.
func FetchGitHubIssues(ctx context.Context, client *http.Client, apiBaseURL, repo, token, state, labels string) ([]GitHubIssue, error) {
	normRepo, err := ParseGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	if strings.TrimSpace(apiBaseURL) == "" {
		apiBaseURL = "https://api.github.com"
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
func MapGitHubIssueStatus(state string, labels []string) string {
	if strings.EqualFold(strings.TrimSpace(state), "closed") {
		return "done"
	}
	for _, raw := range labels {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case l == "in-progress" || l == "in progress" || l == "wip" || l == "status:in_progress":
			return "in_progress"
		case l == "in-review" || l == "review" || l == "status:in_review":
			return "in_review"
		case l == "backlog" || l == "icebox" || l == "status:backlog":
			return "backlog"
		}
	}
	return "todo"
}
