package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/netproxy"
)

var reSafeResourceID = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func buildCLIHTTPClient() (*http.Client, error) {
	mode := strings.TrimSpace(os.Getenv("VP_CLI_PROXY_MODE"))
	proxyURL := strings.TrimSpace(os.Getenv("VP_CLI_PROXY_URL"))
	if mode == "" && proxyURL != "" {
		mode = netproxy.AgentProxyModeCustom
	}
	var noProxy []string
	if raw := strings.TrimSpace(os.Getenv("VP_CLI_NO_PROXY")); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				noProxy = append(noProxy, s)
			}
		}
	}
	cfg := netproxy.AgentProxyConfig{
		Mode:     mode,
		ProxyURL: proxyURL,
		Username: strings.TrimSpace(os.Getenv("VP_CLI_PROXY_USERNAME")),
		Password: os.Getenv("VP_CLI_PROXY_PASSWORD"),
		NoProxy:  noProxy,
	}.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy: cfg.ProxyFuncForEndpoint(false),
		},
	}, nil
}

func buildTasksListPath(projectID string) string {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return "/api/v1/tasks"
	}
	return "/api/v1/tasks?project_id=" + url.QueryEscape(projectID)
}

func buildTaskMovePath(taskID string) (string, error) {
	id := strings.TrimSpace(taskID)
	if id == "" || id == "." || id == ".." || strings.Contains(id, "..") || !reSafeResourceID.MatchString(id) {
		return "", errors.New("invalid task id")
	}
	return "/api/v1/tasks/" + url.PathEscape(id) + "/move", nil
}

func main() {
	baseURL := strings.TrimRight(os.Getenv("VP_URL"), "/")
	token := strings.TrimSpace(os.Getenv("VP_TOKEN"))
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, `vibe-planet-cli — Paseo + Vibe Kanban CLI

Set VP_URL and VP_TOKEN (Personal Access Token).
Commands:
  agents list
  agents enroll-token --name <name>
  projects list
  tasks list [--project <id>]
  tasks create --project <id> --title <title> [--desc <desc>] [--priority medium]
  tasks move --id <id> --status <todo|in_progress|in_review|done>`)
		os.Exit(1)
	}

	call := func(method, path string, body any) {
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, baseURL+path, rd)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		hc, err := buildCLIHTTPClient()
		if err != nil {
			fmt.Fprintln(os.Stderr, netproxy.RedactError(err))
			os.Exit(1)
		}
		resp, err := hc.Do(req)
		if err != nil {
			fmt.Fprintln(os.Stderr, netproxy.RedactError(err))
			os.Exit(1)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			fmt.Fprintf(os.Stderr, "HTTP %d: %s\n", resp.StatusCode, string(out))
			os.Exit(1)
		}
		var pretty bytes.Buffer
		if json.Indent(&pretty, out, "", "  ") == nil {
			fmt.Println(pretty.String())
		} else {
			fmt.Println(string(out))
		}
	}

	switch os.Args[1] {
	case "agents":
		if len(os.Args) >= 3 && os.Args[2] == "enroll-token" {
			fs := flag.NewFlagSet("enroll-token", flag.ExitOnError)
			name := fs.String("name", "devbox", "Agent name")
			_ = fs.Parse(os.Args[3:])
			call("POST", "/api/v1/agents/enrollment-tokens", map[string]any{"name": *name})
		} else {
			call("GET", "/api/v1/agents", nil)
		}
	case "projects":
		call("GET", "/api/v1/projects", nil)
	case "tasks":
		if len(os.Args) < 3 || os.Args[2] == "list" {
			fs := flag.NewFlagSet("list", flag.ExitOnError)
			proj := fs.String("project", "", "Project ID")
			if len(os.Args) >= 3 {
				_ = fs.Parse(os.Args[3:])
			}
			call("GET", buildTasksListPath(*proj), nil)
		} else if os.Args[2] == "create" {
			fs := flag.NewFlagSet("create", flag.ExitOnError)
			proj := fs.String("project", "", "Project ID")
			title := fs.String("title", "", "Task title")
			desc := fs.String("desc", "", "Task description")
			prio := fs.String("priority", "medium", "Priority")
			_ = fs.Parse(os.Args[3:])
			call("POST", "/api/v1/tasks", map[string]any{"project_id": *proj, "title": *title, "description": *desc, "priority": *prio})
		} else if os.Args[2] == "move" {
			fs := flag.NewFlagSet("move", flag.ExitOnError)
			id := fs.String("id", "", "Task ID")
			status := fs.String("status", "todo", "New status")
			_ = fs.Parse(os.Args[3:])
			path, err := buildTaskMovePath(*id)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			call("POST", path, map[string]any{"status": *status, "position": 0})
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown command:", os.Args[1])
		os.Exit(1)
	}
}
